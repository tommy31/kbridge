package controller

import (
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kbridge/internal/api"
	"kbridge/internal/envtesting"
)

// lastSync returns the time of the last sync that the status records.
func lastSync(obj *unstructured.Unstructured) string {
	v, _, _ := unstructured.NestedString(obj.Object, "status", "lastSyncTime")
	return v
}

// TestRejectedCreateNeverTakesLaterBucket guards the object that someone else creates under the spec name after the
// API refused the create of a resource: the resource did not create it, so no later sync adopts it and the deletion
// of the resource leaves it in place. The R2 bucket reads by its spec name, so each sync finds the bucket.
func TestRejectedCreateNeverTakesLaterBucket(t *testing.T) {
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
	waitCondition(t, obj, "False", "AlreadyExists")

	// The sync after that one no longer reads CreateRejected in the condition, and must still know about the refusal.
	before := lastSync(envtesting.Fetch(t, obj))
	time.Sleep(1100 * time.Millisecond)
	poke(t, obj)
	waitState(t, obj, "a later sync", func(cur *unstructured.Unstructured) bool { return lastSync(cur) != before })
	cur := envtesting.Fetch(t, obj)
	if !envtesting.ConditionIs(cur, condSynced, "False", "AlreadyExists") || cur.GetAnnotations()[api.AnnotationExternalName] != "" {
		t.Fatalf("annotations = %v, want the bucket left unadopted with AlreadyExists", cur.GetAnnotations())
	}

	envtesting.DeleteAndWait(t, obj)
	if _, ok := cloud.r2.bucket("default/kb-shadow"); !ok {
		t.Fatal("the deletion of the resource deleted a bucket that the resource did not create")
	}
	cloud.r2.mu.Lock()
	delete(cloud.r2.buckets, "default/kb-shadow")
	delete(cloud.r2.recreateBlocked, "default/kb-shadow")
	cloud.r2.mu.Unlock()
}
