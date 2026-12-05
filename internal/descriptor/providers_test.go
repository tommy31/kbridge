package descriptor

import (
	"context"
	"reflect"
	"testing"
)

// These tests evaluate the shipped descriptors against synthetic API responses,
// so that a change in the expression language or in a descriptor shows up before
// any call reaches a real API.

// shippedResource loads the repository descriptors and returns one resource by key.
func shippedResource(t *testing.T, key string) *Resource {
	t.Helper()
	set, err := Load("../../providers", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range set.Resources {
		if r.Spec.Provider+"/"+r.Metadata.Name == key {
			return r
		}
	}
	t.Fatalf("resource %s not found", key)
	return nil
}

// assertEval evaluates e with vars and compares the result with want.
func assertEval(t *testing.T, e *Expr, vars Vars, want any) {
	t.Helper()
	got, err := e.Eval(context.Background(), vars)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// step builds the CEL view of one HTTP response.
func step(status int64, headers map[string]any, body any) map[string]any {
	return map[string]any{"status": status, "headers": headers, "body": body}
}

func TestS3BucketObserve(t *testing.T) {
	r := shippedResource(t, "aws/s3-bucket")
	head := step(200, map[string]any{"x-amz-bucket-region": "eu-west-3"}, nil)
	tests := []struct {
		name       string
		versioning any
		tags       map[string]any
		want       map[string]any
	}{
		{
			"versioned with several tags",
			map[string]any{"VersioningConfiguration": map[string]any{"Status": "Enabled"}},
			step(200, nil, map[string]any{"Tagging": map[string]any{"TagSet": map[string]any{"Tag": []any{
				map[string]any{"Key": "team", "Value": "sre"},
				map[string]any{"Key": "env", "Value": "prod"},
			}}}}),
			map[string]any{"region": "eu-west-3", "versioning": "Enabled", "tags": map[string]any{"team": "sre", "env": "prod"}},
		},
		{
			"never versioned with one tag",
			map[string]any{"VersioningConfiguration": map[string]any{}},
			step(200, nil, map[string]any{"Tagging": map[string]any{"TagSet": map[string]any{"Tag": map[string]any{"Key": "team", "Value": "sre"}}}}),
			map[string]any{"region": "eu-west-3", "versioning": "Suspended", "tags": map[string]any{"team": "sre"}},
		},
		{
			"no tag set",
			map[string]any{"VersioningConfiguration": map[string]any{"Status": "Suspended"}},
			step(404, nil, map[string]any{"Error": map[string]any{"Code": "NoSuchTagSet"}}),
			map[string]any{"region": "eu-west-3", "versioning": "Suspended", "tags": map[string]any{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			steps := map[string]any{"head": head, "versioning": step(200, nil, tt.versioning), "tags": tt.tags}
			assertEval(t, r.Spec.Operations.Read.Observe, Vars{Steps: steps}, tt.want)
		})
	}
}

func TestS3BucketWrites(t *testing.T) {
	r := shippedResource(t, "aws/s3-bucket")
	create := r.Spec.Operations.Create.Steps[0].Body
	assertEval(t, create, Vars{Spec: map[string]any{"region": "us-east-1"}}, nil)
	assertEval(t, create, Vars{Spec: map[string]any{"region": "eu-west-3"}},
		map[string]any{"CreateBucketConfiguration": map[string]any{"LocationConstraint": "eu-west-3"}})

	update := r.Spec.Operations.Update.Steps
	spec := map[string]any{"tags": map[string]any{"team": "sre"}, "versioning": "Enabled"}
	assertEval(t, update[1].Body, Vars{Spec: spec},
		map[string]any{"Tagging": map[string]any{"TagSet": map[string]any{"Tag": []any{map[string]any{"Key": "team", "Value": "sre"}}}}})

	cleared := Vars{Spec: map[string]any{"tags": map[string]any{}}, Changed: []string{"tags"}}
	for i, want := range []bool{false, false, true} {
		got, err := update[i].When.EvalBool(context.Background(), cleared)
		if err != nil || got != want {
			t.Fatalf("update step %d when = %v, %v, want %v", i, got, err, want)
		}
	}
}

func TestS3ErrorMessage(t *testing.T) {
	msg := shippedResource(t, "aws/s3-bucket").provider.Spec.ErrorMessage
	body := map[string]any{"Error": map[string]any{"Code": "NoSuchBucket", "Message": "The specified bucket does not exist"}}
	assertEval(t, msg, Vars{Response: step(404, nil, body)}, "NoSuchBucket: The specified bucket does not exist")
	assertEval(t, msg, Vars{Response: step(403, nil, nil)}, "")
}

func TestR2Bucket(t *testing.T) {
	r := shippedResource(t, "cloudflare/r2-bucket")
	create := r.Spec.Operations.Create.Steps[0].Body
	assertEval(t, create, Vars{Spec: map[string]any{"name": "b"}}, map[string]any{"name": "b"})
	assertEval(t, create, Vars{Spec: map[string]any{"name": "b", "locationHint": "weur", "storageClass": "Standard"}},
		map[string]any{"name": "b", "locationHint": "weur", "storageClass": "Standard"})

	jurisdiction := r.Spec.Headers["cf-r2-jurisdiction"]
	assertEval(t, jurisdiction, Vars{Spec: map[string]any{}}, "default")
	assertEval(t, jurisdiction, Vars{Spec: map[string]any{"jurisdiction": "eu"}}, "eu")

	assertEval(t, r.Spec.Params["account"], Vars{Config: map[string]any{"accountId": "acc-1"}}, "acc-1")

	result := map[string]any{"name": "b", "location": "weur", "jurisdiction": "eu", "storage_class": "Standard"}
	steps := map[string]any{"get": step(200, nil, map[string]any{"result": result, "success": true})}
	assertEval(t, r.Spec.Operations.Read.Observe, Vars{Steps: steps}, map[string]any{"jurisdiction": "eu", "storageClass": "Standard"})

	errBody := map[string]any{"errors": []any{map[string]any{"code": int64(10006), "message": "bucket not found"}}}
	assertEval(t, r.provider.Spec.ErrorMessage, Vars{Response: step(404, nil, errBody)}, "10006: bucket not found")
}

func TestProxmoxStorageObserve(t *testing.T) {
	r := shippedResource(t, "proxmox/storage")
	spec := map[string]any{"name": "backups", "type": "dir", "path": "/srv/backups", "content": []any{"backup", "iso"}}
	list := func(entries ...any) map[string]any {
		return map[string]any{"list": step(200, nil, map[string]any{"data": entries})}
	}
	local := map[string]any{"storage": "local", "type": "dir", "path": "/var/lib/vz", "content": "iso,vztmpl"}
	tests := []struct {
		name  string
		steps map[string]any
		want  any
	}{
		{"absent", list(local), nil},
		{
			"same content in another order",
			list(local, map[string]any{"storage": "backups", "type": "dir", "path": "/srv/backups", "content": "iso,backup", "digest": "abc"}),
			map[string]any{"type": "dir", "path": "/srv/backups", "content": []any{"backup", "iso"}, "disable": false},
		},
		{
			"different content, disabled",
			list(map[string]any{"storage": "backups", "type": "dir", "path": "/srv/backups", "content": "snippets,backup", "disable": int64(1)}),
			map[string]any{"type": "dir", "path": "/srv/backups", "content": []any{"backup", "snippets"}, "disable": true},
		},
		{
			"nfs",
			list(map[string]any{"storage": "backups", "type": "nfs", "server": "10.0.0.5", "export": "/export/pve", "path": "/mnt/pve/backups", "content": "backup"}),
			map[string]any{"type": "nfs", "server": "10.0.0.5", "export": "/export/pve", "path": "/mnt/pve/backups", "content": []any{"backup"}, "disable": false},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertEval(t, r.Spec.Operations.Read.Observe, Vars{Spec: spec, Steps: tt.steps}, tt.want)
		})
	}
}

func TestProxmoxStorageWrites(t *testing.T) {
	r := shippedResource(t, "proxmox/storage")
	create := r.Spec.Operations.Create.Steps[0].Body
	assertEval(t, create, Vars{Spec: map[string]any{"name": "backups", "type": "dir", "path": "/srv/backups", "content": []any{"backup", "iso"}}},
		map[string]any{"storage": "backups", "type": "dir", "path": "/srv/backups", "content": "backup,iso"})
	assertEval(t, create, Vars{Spec: map[string]any{"name": "nas", "type": "nfs", "server": "10.0.0.5", "export": "/export/pve", "content": []any{"backup"}, "disable": true}},
		map[string]any{"storage": "nas", "type": "nfs", "server": "10.0.0.5", "export": "/export/pve", "content": "backup", "disable": int64(1)})

	update := r.Spec.Operations.Update.Steps[0].Body
	spec := map[string]any{"content": []any{"backup", "snippets"}, "disable": false}
	assertEval(t, update, Vars{Spec: spec, Changed: []string{"content"}}, map[string]any{"content": "backup,snippets"})
	assertEval(t, update, Vars{Spec: spec, Changed: []string{"content", "disable"}}, map[string]any{"content": "backup,snippets", "disable": int64(0)})

	guard := r.Spec.Operations.Delete.Steps[1].When
	for _, tt := range []struct {
		storages []any
		want     bool
	}{
		{[]any{map[string]any{"storage": "backups"}}, true},
		{[]any{map[string]any{"storage": "local"}}, false},
	} {
		steps := map[string]any{"list": step(200, nil, map[string]any{"data": tt.storages})}
		got, err := guard.EvalBool(context.Background(), Vars{Spec: map[string]any{"name": "backups"}, Steps: steps})
		if err != nil || got != tt.want {
			t.Fatalf("delete guard with %v = %v, %v, want %v", tt.storages, got, err, tt.want)
		}
	}
}

func TestProxmoxErrorMessage(t *testing.T) {
	msg := shippedResource(t, "proxmox/storage").provider.Spec.ErrorMessage
	body := map[string]any{
		"data":    nil,
		"message": "Parameter verification failed.\n",
		"errors":  map[string]any{"type": "value 'zfs' does not have a value in the enumeration 'dir, nfs'\n", "content": "invalid format\n"},
	}
	assertEval(t, msg, Vars{Response: step(400, nil, body)},
		"Parameter verification failed. content: invalid format; type: value 'zfs' does not have a value in the enumeration 'dir, nfs'")
	assertEval(t, msg, Vars{Response: step(500, nil, map[string]any{"data": nil})}, "")
	assertEval(t, msg, Vars{Response: step(502, nil, nil)}, "")
}
