package controller

import (
	"testing"

	"kbridge/internal/api"
	"kbridge/internal/envtesting"
)

// TestRejectedCreateAdoptsLaterBucket documents a current behaviour that the refactoring keeps: after the API refuses a
// create, a bucket that appears under the spec name is adopted at the next sync, although the resource did not create
// it and carries no adopt annotation. The R2 bucket reads by its spec name, so the sync finds the bucket before it
// reaches the create, and adopt does not look at the CreateRejected reason.
func TestRejectedCreateAdoptsLaterBucket(t *testing.T) {
	envtesting.RequireEnv(t)
	obj := envtesting.ManagedObject(r2GVK, "shadow", "cloudflare", map[string]any{"name": "kb-shadow"}, nil)
	// The fake refuses a create under this name, as Cloudflare does for a name deleted a minute ago.
	cloud.r2.deleteOutside("default/kb-shadow")
	envtesting.Create(t, obj)
	waitCondition(t, obj, "False", "CreateRejected")

	// Someone outside kbridge creates a bucket under the same name.
	cloud.r2.mu.Lock()
	cloud.r2.buckets["default/kb-shadow"] = &r2Bucket{Name: "kb-shadow", Location: "enam", Jurisdiction: "default", StorageClass: "Standard"}
	cloud.r2.mu.Unlock()

	poke(t, obj)
	waitSynced(t, obj)
	cur := envtesting.Fetch(t, obj)
	if ann := cur.GetAnnotations(); ann[api.AnnotationExternalName] != "kb-shadow" || ann[api.AnnotationCreatePending] != "" {
		t.Fatalf("annotations = %v, want the bucket adopted under its name", ann)
	}
	envtesting.DeleteAndWait(t, obj)
}
