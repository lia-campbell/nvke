// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package installbundle

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/dsx-ai-factory/nvke/cli/internal/bootstrap/controllerdeploy"
	"github.com/dsx-ai-factory/nvke/cli/internal/bootstrap/sitespec"
	"github.com/dsx-ai-factory/nvke/cli/internal/bootstrap/untaint"
)

type Inputs struct {
	Site                                                    *sitespec.SiteSpec
	Domain, SiteEndpoint                                    string
	Endpoint, Org, APIName, Token, User, Password, Database string
	CA, Key                                                 []byte
}

func ReadInputs(s *sitespec.SiteSpec, domain string, siteBundle bool) (Inputs, error) {
	i := Inputs{Site: s, Domain: domain, Endpoint: os.Getenv("NVKECTL_NICO_ENDPOINT"), Org: os.Getenv("NVKECTL_NICO_ORG_ID"), APIName: os.Getenv("NVKECTL_NICO_API_NAME"), Token: os.Getenv("NVKECTL_NICO_TOKEN"), User: os.Getenv("NVKECTL_NODE_USER"), Password: os.Getenv("NVKECTL_NODE_PASSWORD"), Database: os.Getenv("NVKECTL_DATABASE_PASSWORD")}
	i.SiteEndpoint = s.Cluster.ControlPlaneVIP
	if i.SiteEndpoint == "" && len(s.Cluster.Nodes) == 1 {
		i.SiteEndpoint = s.Cluster.Nodes[0].IP
	}
	if siteBundle {
		u, e := url.Parse(i.Endpoint)
		if e != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || (u.Scheme == "http" && os.Getenv(sitespec.NicoInsecureEndpointEnv) != "1") || u.User != nil || i.Org == "" || i.Token == "" || i.User == "" || i.Password == "" {
			return i, errors.New("site bundle requires NVKECTL_NICO_ENDPOINT, NVKECTL_NICO_ORG_ID, NVKECTL_NICO_TOKEN, NVKECTL_NODE_USER and NVKECTL_NODE_PASSWORD")
		}
		if i.APIName == "" {
			i.APIName = "forge"
		}
	}
	if s.Spire.CACertFile != "" {
		var e error
		i.CA, e = os.ReadFile(s.Spire.CACertFile)
		if e != nil {
			return i, e
		}
		i.Key, e = os.ReadFile(s.Spire.CAKeyFile)
		if e != nil {
			return i, e
		}
	}
	return i, nil
}

func ensureSecret(ctx context.Context, k kubernetes.Interface, ns, name string, data map[string][]byte, generated bool) (*core.Secret, error) {
	client := k.CoreV1().Secrets(ns)
	s := &core.Secret{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: ns, Labels: map[string]string{"app.kubernetes.io/managed-by": "nvkectl"}}, Type: core.SecretTypeOpaque, Data: data}
	obj, err := client.Create(ctx, s, meta.CreateOptions{})
	if !apierrors.IsAlreadyExists(err) {
		return obj, err
	}
	obj, err = client.Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	if obj.Type != core.SecretTypeOpaque || obj.Labels["app.kubernetes.io/managed-by"] != "nvkectl" {
		return nil, fmt.Errorf("existing Secret %s/%s has incompatible type or ownership", ns, name)
	}
	for key, want := range data {
		if len(obj.Data[key]) == 0 || ((!generated || key != "password") && !bytes.Equal(obj.Data[key], want)) {
			return nil, fmt.Errorf("existing Secret %s/%s has incompatible key %q", ns, name, key)
		}
	}
	return obj, nil
}

func (b *Verified) prerequisites(ctx context.Context, k kubernetes.Interface, i Inputs) error {
	ns := []string{"postgres", "temporal", "spire-server", "nvke-controller", "nvke-system"}
	if b.role == "site" || i.Site.IsNico() {
		ns = append(ns, "capnico-system")
	}
	for _, name := range ns {
		obj := &core.Namespace{ObjectMeta: meta.ObjectMeta{Name: name}}
		if name == "capnico-system" {
			obj.Labels = map[string]string{"app.kubernetes.io/managed-by": "Helm"}
			obj.Annotations = map[string]string{"meta.helm.sh/release-name": "capnico", "meta.helm.sh/release-namespace": "kube-system"}
		}
		if _, err := k.CoreV1().Namespaces().Create(ctx, obj, meta.CreateOptions{}); err != nil && !apierrors.IsAlreadyExists(err) {
			return err
		}
	}
	db := i.Database
	if db == "" {
		var raw [32]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return err
		}
		db = hex.EncodeToString(raw[:])
	}
	pg, e := ensureSecret(ctx, k, "postgres", "postgres-postgresql", map[string][]byte{"username": []byte("postgres"), "password": []byte(db)}, i.Database == "")
	if e != nil {
		return e
	}
	pw := pg.Data["password"]
	connection := url.URL{Scheme: "postgresql", User: url.UserPassword("postgres", string(pw)), Host: "postgres-postgresql.postgres.svc.cluster.local:5432", Path: "/nvke-controller", RawQuery: "sslmode=disable"}
	secrets := []struct {
		ns, name string
		data     map[string][]byte
	}{
		{"temporal", "nvke-database", map[string][]byte{"postgres-password": pw}},
		{"nvke-controller", "nvke-database", map[string][]byte{"database-connection-string": []byte(connection.String())}},
	}
	for _, s := range secrets {
		if _, e = ensureSecret(ctx, k, s.ns, s.name, s.data, false); e != nil {
			return e
		}
	}
	if len(i.CA) > 0 {
		if _, e = ensureSecret(ctx, k, "spire-server", "spiffe-upstream-ca", map[string][]byte{"tls.crt": i.CA, "tls.key": i.Key, "bundle.crt": i.CA}, false); e != nil {
			return e
		}
	}
	if b.role == "site" || i.Site.IsNico() {
		if _, e = ensureSecret(ctx, k, "capnico-system", "nico-credentials", map[string][]byte{"endpoint": []byte(i.Endpoint), "orgID": []byte(i.Org), "apiName": []byte(i.APIName), "token": []byte(i.Token)}, false); e != nil {
			return e
		}
		_, e = ensureSecret(ctx, k, "nvke-controller", "dgxc-tenant-credentials", map[string][]byte{"user": []byte(i.User), "password": []byte(i.Password)}, false)
	}
	return e
}

func (b *Verified) overrides(name string, i Inputs) map[string]any {
	values := map[string]any{}
	for _, binding := range b.descriptor.Settings {
		if binding.To.Component != name {
			continue
		}
		var value any = i.Site.ClusterName
		switch binding.From {
		case "constant":
			value = binding.Value
		case "spire.trustDomain":
			value = i.Domain
		case "site.controlPlaneEndpoint":
			value = i.SiteEndpoint
			if value == "" {
				continue
			}
		}
		fields := strings.Split(binding.To.Path, ".")
		parent := values
		for _, field := range fields[:len(fields)-1] {
			sub, ok := parent[field].(map[string]any)
			if !ok {
				sub = map[string]any{}
				parent[field] = sub
			}
			parent = sub
		}
		parent[fields[len(fields)-1]] = value
	}
	if name == "nvke-controller" && b.role == "seed" && i.Site.IsNico() {
		spiffe, ok := values["spiffe"].(map[string]any)
		if !ok {
			spiffe = map[string]any{}
			values["spiffe"] = spiffe
		}
		spiffe["spire"] = map[string]any{"serverAddress": i.Site.Spire.ExternalAddress, "serverPort": fmt.Sprint(controllerdeploy.SPIREServerNodePort)}
	}
	if name == "spire" {
		tpm := map[string]any{"enabled": true, "checksum": controllerdeploy.SpireTPMDirectChecksum(runtime.GOARCH)}
		if b.role == "seed" && !i.Site.IsNico() {
			tpm["hashes"] = i.Site.Cluster.TPMEKThumbprints()
		}
		server := map[string]any{"nodeAttestor": map[string]any{"tpmDirect": tpm}, "adminIDs": []string{"spiffe://" + i.Domain + "/nvke-service/nvke-controller"}}
		if len(i.CA) > 0 {
			server["upstreamAuthority"] = map[string]any{"disk": map[string]any{"enabled": true, "secret": map[string]any{"create": false, "name": "spiffe-upstream-ca"}}}
		}
		values["spire-server"] = server
	}
	return values
}

func (b *Verified) Install(ctx context.Context, kube string, i Inputs) error {
	abs, e := filepath.Abs(kube)
	if e != nil {
		return e
	}
	if b.role == "site" && i.SiteEndpoint == "" {
		config, err := clientcmd.BuildConfigFromFlags("", abs)
		if err != nil {
			return err
		}
		endpoint, err := url.Parse(config.Host)
		if err != nil || endpoint.Hostname() == "" {
			return errors.New("site kubeconfig has no API endpoint")
		}
		i.SiteEndpoint = endpoint.Hostname()
	}
	k, e := untaint.NewClient(abs)
	if e != nil {
		return e
	}
	if e = b.prerequisites(ctx, k, i); e != nil {
		return e
	}
	work, e := os.MkdirTemp(filepath.Dir(b.directory), "helmfile-")
	if e != nil {
		return e
	}
	if e = os.CopyFS(work, os.DirFS(b.directory)); e != nil {
		return e
	}
	var children []map[string]string
	for _, level := range b.levels {
		children = append(children, map[string]string{"path": level.file})
		for idx, r := range level.releases {
			values := b.overrides(r.Name, i)
			if len(values) == 0 {
				continue
			}
			file := "./nvke-settings-" + r.Name + ".yaml"
			data, e := yaml.Marshal(values)
			if e != nil {
				return e
			}
			if e = os.WriteFile(filepath.Join(work, file), data, 0o600); e != nil {
				return e
			}
			level.releases[idx].Values = append(r.Values, file)
		}
		data, e := yaml.Marshal(map[string]any{"helmDefaults": map[string]any{"wait": true, "timeout": 600, "createNamespace": true}, "releases": level.releases})
		if e != nil {
			return e
		}
		if e = os.WriteFile(filepath.Join(work, level.file), data, 0o600); e != nil {
			return e
		}
	}
	entry, e := yaml.Marshal(map[string]any{"helmfiles": children})
	if e != nil {
		return e
	}
	if e = os.WriteFile(filepath.Join(work, "helmfile.yaml"), entry, 0o600); e != nil {
		return e
	}
	cmd := exec.CommandContext(ctx, "helmfile", "--kubeconfig", abs, "--file", "helmfile.yaml", "sync", "--skip-deps", "--sync-args=--no-hooks")
	cmd.Dir = work
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	cmd.Env = toolEnv(work)
	return cmd.Run()
}
