package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// Kubernetes reaches one cluster with a service account's token. The key file
// is JSON with the server's address and, in base64, its certificate and token.
type Kubernetes struct{ file string }

func newKubernetes(c AccountCfg) (*Kubernetes, error) {
	if c.TokenFile == "" {
		return nil, errors.New("token_file is missing")
	}
	return &Kubernetes{c.TokenFile}, nil
}

func (k *Kubernetes) open() (*client, error) {
	bad := errors.New("the Kubernetes key file is damaged")
	b, err := os.ReadFile(k.file)
	if err != nil {
		return nil, errors.New("the Kubernetes key file cannot be read")
	}
	var f struct {
		Server    string
		CA, Token []byte // base64 in the file
	}
	if json.Unmarshal(b, &f) != nil || len(f.Token) == 0 {
		return nil, bad
	}
	u, err := url.Parse(f.Server)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, errors.New("the cluster's address must start with https://")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(f.CA) {
		return nil, bad
	}
	c := newClient("Kubernetes", strings.TrimRight(f.Server, "/"), k.file, map[string]string{"Accept": "application/json"})
	c.auth = func(context.Context, string) (string, error) { return strings.TrimSpace(string(f.Token)), nil }
	// Only the cluster's own certificate is trusted, not the public ones.
	c.http.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true}
	return c, nil
}

type kubeObject struct {
	Metadata struct {
		Name, UID         string
		CreationTimestamp string
		DeletionTimestamp string
	}
	Spec struct {
		Replicas *int
		Template struct {
			Spec struct{ Containers []struct{ Image string } }
		}
	}
}

func kubePath(op string, p map[string]string) string {
	if op == "kubernetes.namespace.delete" {
		return "/api/v1/namespaces/" + url.PathEscape(p["namespace"])
	}
	return "/apis/apps/v1/namespaces/" + url.PathEscape(p["namespace"]) + "/deployments/" + url.PathEscape(p["deployment"])
}

func (k *Kubernetes) read(ctx context.Context, op string, p map[string]string) (*client, kubeObject, error) {
	var o kubeObject
	switch op {
	case "kubernetes.deployment.stop", "kubernetes.deployment.delete":
	case "kubernetes.namespace.delete":
		if n := p["namespace"]; n == "default" || strings.HasPrefix(n, "kube-") {
			return nil, o, errors.New("the cluster needs this namespace, so it is never deleted")
		}
	default:
		return nil, o, errors.New("operation not supported")
	}
	c, err := k.open()
	if err != nil {
		return nil, o, err
	}
	if _, err := c.call(ctx, http.MethodGet, kubePath(op, p), nil, &o); err != nil {
		return nil, o, err
	}
	if o.Metadata.UID == "" || o.Metadata.Name == "" {
		return nil, o, errors.New("Kubernetes sent an answer that could not be read")
	}
	if o.Metadata.DeletionTimestamp != "" {
		return nil, o, errors.New("this is already being deleted")
	}
	return c, o, nil
}

func (k *Kubernetes) Check(ctx context.Context) error {
	c, err := k.open()
	if err == nil {
		_, err = c.call(ctx, http.MethodGet, "/apis/apps/v1/deployments?limit=1", nil, nil)
	}
	return err
}

func (k *Kubernetes) Inspect(ctx context.Context, op string, p map[string]string) (map[string]string, error) {
	c, o, err := k.read(ctx, op, p)
	if err != nil {
		return nil, err
	}
	f := map[string]string{"Name": o.Metadata.Name, "Object ID": o.Metadata.UID, "Created": o.Metadata.CreationTimestamp, "Cluster": c.base}
	if op != "kubernetes.namespace.delete" {
		n, images := 1, []string{}
		if o.Spec.Replicas != nil {
			n = *o.Spec.Replicas
		}
		for _, x := range o.Spec.Template.Spec.Containers {
			images = append(images, x.Image)
		}
		if n == 0 && op == "kubernetes.deployment.stop" {
			return nil, errors.New("this deployment is already stopped")
		}
		f["Copies"], f["Image"] = fmt.Sprint(n), orNone(strings.Join(images, ", "))
		return f, nil
	}
	// If any of these cannot be listed, stop: approvers must not see half of it.
	for _, x := range [][2]string{{"Deployments", "/apis/apps/v1/namespaces/%s/deployments"}, {"Stateful apps", "/apis/apps/v1/namespaces/%s/statefulsets"},
		{"Stored data", "/api/v1/namespaces/%s/persistentvolumeclaims"}, {"Services", "/api/v1/namespaces/%s/services"}} {
		var list struct {
			Metadata struct{ Continue string }
			Items    *[]kubeObject
		}
		if _, err := c.call(ctx, http.MethodGet, fmt.Sprintf(x[1], url.PathEscape(p["namespace"]))+"?limit=100", nil, &list); err != nil {
			return nil, err
		}
		if list.Items == nil {
			return nil, errors.New("Kubernetes sent an answer that could not be read")
		}
		names := []string{}
		for _, i := range *list.Items {
			names = append(names, i.Metadata.Name)
		}
		if f[x[0]] = "none"; len(names) > 0 {
			f[x[0]] = summary(names, list.Metadata.Continue != "")
		}
	}
	return f, nil
}

func (k *Kubernetes) Execute(ctx context.Context, op string, p map[string]string) (string, error) {
	c, o, err := k.read(ctx, op, p)
	if err != nil {
		return "", err
	}
	// The ID makes the cluster refuse if something else now has this name.
	if op == "kubernetes.deployment.stop" {
		var now kubeObject
		if _, err := c.call(ctx, http.MethodPatch, kubePath(op, p), mergePatch{"metadata": map[string]string{"uid": o.Metadata.UID}, "spec": map[string]int{"replicas": 0}}, &now); err != nil {
			return "", err
		}
		if now.Spec.Replicas == nil || *now.Spec.Replicas != 0 {
			return "", fmt.Errorf("%w: Kubernetes did not confirm the change", errUnknown)
		}
		return "Scaled to zero copies", nil
	}
	if _, err := c.call(ctx, http.MethodDelete, kubePath(op, p), map[string]any{"kind": "DeleteOptions", "apiVersion": "v1", "propagationPolicy": "Background",
		"preconditions": map[string]string{"uid": o.Metadata.UID}}, nil); err != nil {
		return "", err
	}
	return "Kubernetes accepted the deletion", nil
}
