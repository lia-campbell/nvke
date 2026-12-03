# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

"""Offline POC renderer for the ADR-33 directives used by NVKE's checked-in specs."""
import argparse
import json
import pathlib
import re
import sys

import yaml
from jsonschema import Draft202012Validator
from yaml.nodes import MappingNode, ScalarNode, SequenceNode

POC = pathlib.Path(__file__).resolve().parents[1]
EXPORTS = POC.parent / "release/exports"
SCHEMA = POC.parent / "cli/schemas/v1alpha1/install-manifest.schema.yaml"
FACT = re.compile(r"/outputs/([a-z0-9-]+)/(ociURL|digest)")
STRING = "tag:yaml.org,2002:str"


def fields(node):
    if not isinstance(node, MappingNode):
        raise ValueError("expected a mapping")
    result = {}
    for key, value in node.value:
        if key.tag != STRING or key.value in result:
            raise ValueError("invalid or duplicate mapping key")
        result[key.value] = value
    return result


def fill(node, outputs):
    if isinstance(node, ScalarNode):
        if node.value.startswith(("oci://", "sha256:")) and not any(
            node.value == output.get(key) for output in outputs.values() for key in ("ociURL", "digest")
        ):
            raise ValueError("unbound artifact literal")
        return node
    if isinstance(node, SequenceNode):
        node.value = [fill(child, outputs) for child in node.value]
        return node
    items = fields(node)
    if items.keys() == {"$from"}:
        path = items["$from"]
        match = FACT.fullmatch(path.value) if path.tag == STRING else None
        if not match:
            raise ValueError("unsupported Release fact")
        output, key = match.groups()
        value = outputs.get(output, {}).get(key)
        if not isinstance(value, str):
            raise ValueError(f"missing Release fact {path.value}")
        if key == "ociURL" and not value.startswith("oci://"):
            raise ValueError(f"expected an OCI repository at {path.value}")
        return ScalarNode(STRING, value)
    # NVKE's specs only use $from. Reject unsupported directives in this preview.
    if any(key.startswith("$") for key in items):
        raise ValueError("unsupported export directive")
    node.value = [(key, fill(child, outputs)) for key, child in node.value]
    return node


def render(spec_file, outputs):
    raw = spec_file.read_bytes()
    if any(isinstance(t, (yaml.AliasToken, yaml.AnchorToken, yaml.TagToken)) for t in yaml.scan(raw)):
        raise ValueError("anchors, aliases and explicit tags are unsupported")
    spec = fields(yaml.compose(raw))
    header = {
        "apiVersion": "nvkr.dev/release-export/v1", "kind": "ReleaseExport",
        "name": "nvke-" + spec_file.stem, "schema": {"pin": "nvke-install-schema"},
        "output": {"format": "yaml"},
    }
    if spec.keys() != header.keys() | {"template"}:
        raise ValueError("invalid export spec fields")
    for key, expected in header.items():
        node = spec[key]
        if isinstance(node, MappingNode):
            fields(node)
        if yaml.safe_load(yaml.serialize(node)) != expected:
            raise ValueError(f"unexpected {key} in {spec_file}")
    rendered = yaml.serialize(fill(spec["template"], outputs))
    schema = yaml.safe_load(SCHEMA.read_bytes())
    Draft202012Validator(schema).validate(yaml.safe_load(rendered))
    return rendered


def publish(stage, registry, full_spec=None):
    local = yaml.safe_load((stage / "install-manifest.yaml").read_bytes())
    provider = local["siteNodeProvider"]
    if provider not in ("provisioned", "nico"):
        raise ValueError("unknown site node provider")
    full = full_spec or EXPORTS / f"{provider}-full.yaml"
    outputs = {}
    for role in ("seed", "site"):
        receipt = json.loads((stage / f"{role}.json").read_bytes())
        outputs[f"nvke-{role}-bundle"] = {
            "ociURL": f"oci://{registry}/install-{role}", "digest": receipt["digest"],
        }
    (stage / "release-outputs.json").write_text(json.dumps(outputs, indent=2) + "\n")
    for spec, filename in [(full, "install-manifest.yaml"), (EXPORTS / f"{provider}-seed.yaml", "seed-only.yaml")]:
        rendered = render(spec, outputs)
        manifest = yaml.safe_load(rendered)
        if ("managementPlane" in manifest) != (filename == "install-manifest.yaml"):
            raise ValueError(f"{spec.name}: unexpected bundle roles")
        if manifest["siteNodeProvider"] != provider:
            raise ValueError(f"{spec.name}: siteNodeProvider differs from packaged input")
        for field, descriptor in manifest.items():
            if field in ("seed", "managementPlane"):
                for key in ("installTimeSettings", "deploymentTool"):
                    if descriptor[key] != local[field][key]:
                        raise ValueError(f"{spec.name}: {field}.{key} differs from packaged input")
        (stage / filename).write_text(rendered)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("spec", type=pathlib.Path)
    parser.add_argument("outputs", type=pathlib.Path, help="lab JSON map of named Release output facts")
    args = parser.parse_args()
    rendered = render(args.spec, json.loads(args.outputs.read_bytes()))
    print("Offline preview from unverified release facts.", file=sys.stderr)
    print(rendered, end="")
