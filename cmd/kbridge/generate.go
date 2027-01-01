package main

import (
	"io"

	"kbridge/internal/gen"
)

// generate prints the CRDs and RBAC the enabled resources need.
func generate(args []string, stdout, stderr io.Writer) error {
	fs, load := newFlagSet("gen", stderr)
	namespace := fs.String("namespace", "kbridge", "namespace the controller runs in")
	serviceAccount := fs.String("service-account", "kbridge", "service account the controller runs as")
	if err := parse(fs, args); err != nil {
		return err
	}
	set, err := load()
	if err != nil {
		return err
	}
	objs, err := gen.Manifests(set, gen.Options{Namespace: *namespace, ServiceAccount: *serviceAccount})
	if err != nil {
		return err
	}
	return gen.Write(stdout, objs)
}
