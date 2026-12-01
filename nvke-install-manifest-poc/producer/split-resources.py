# SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
# SPDX-License-Identifier: Apache-2.0

"""Keep manifest inputs below AICR's size limit, at Kubernetes document boundaries."""
from pathlib import Path
import re

catalog = Path(__file__).parent / "catalog"
for component in ("capi-core", "capi-bootstrap", "capi-control-plane", "cert-manager", "capnico", "provisioned-provider"):
    root = catalog / "components" / component
    source = root / "resources.yaml"
    content = source.read_text()
    objects = [s for s in re.split(r"^---[ \t]*$", content, flags=re.M) if s.strip()]
    batches = [""]
    for obj in objects:
        if len(batches[-1]) + len(obj) > 800_000:
            batches.append("")
        batches[-1] += "---\n" + obj.lstrip("\n")
    paths = []
    for i, batch in enumerate(batches, 1):
        path = root / f"resources-{i}.yaml"
        # Both AICR and Helm interpret Go template delimiters. Preserve the
        # upstream CRD's examples through both evaluations.
        for _ in range(2):
            batch = batch.replace("{{", '{{ "{{" }}')
        path.write_text(batch)
        paths.append(str(path.relative_to(catalog)))
    for overlay in (catalog / "overlays").glob("*.yaml"):
        body = overlay.read_text()
        body = re.sub(rf"(?m)(?:^        - components/{component}/resources(?:-\d+)?\.yaml\n)+", "".join(f"        - {p}\n" for p in paths), body)
        overlay.write_text(body)
    source.unlink()
