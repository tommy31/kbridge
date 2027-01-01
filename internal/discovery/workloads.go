package discovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/providerconfig"
)

// WorkloadOptions describes the pod that runs discovery; the controller copies most of it from its own pod.
type WorkloadOptions struct {
	Image              string
	ImagePullPolicy    corev1.PullPolicy
	ImagePullSecrets   []corev1.LocalObjectReference
	ServiceAccount     string
	PodSecurityContext *corev1.PodSecurityContext
	SecurityContext    *corev1.SecurityContext
	// Env, Volumes and VolumeMounts give discovery the descriptors, the proxy and the credentials that the controller has.
	Env          []corev1.EnvVar
	EnvFrom      []corev1.EnvFromSource
	Volumes      []corev1.Volume
	VolumeMounts []corev1.VolumeMount
	// The scheduling settings let the pod run where the controller is allowed to.
	NodeSelector      map[string]string
	Tolerations       []corev1.Toleration
	Affinity          *corev1.Affinity
	PriorityClassName string
	// Args select the descriptors and the enabled resources, as the controller flags do.
	Args []string
}

// workloadRecheck makes a deleted Job or Deployment come back without a watch on every Job and Deployment of the cluster.
const workloadRecheck = 10 * time.Minute

// workloads runs the discovery Job or Deployment of each ProviderConfig that sets spec.discovery.
type workloads struct {
	client    client.Client
	reader    client.Reader
	namespace string
	// opts is nil when the controller could not describe the pod to run; unavailable then tells why.
	opts        *WorkloadOptions
	unavailable error
}

// WorkloadSetup tells how the discovery workloads run. Options is nil when the controller cannot describe its pod,
// and Unavailable then tells why; a ProviderConfig that asks for a discovery reports it.
type WorkloadSetup struct {
	Namespace   string
	Options     *WorkloadOptions
	Unavailable error
}

// Enabled reports whether an enabled resource of set describes a discovery.
func Enabled(set *descriptor.Set) bool {
	return slices.ContainsFunc(set.Resources, func(r *descriptor.Resource) bool { return r.Spec.Discovery != nil })
}

// SetupWorkloads registers the controller of the discovery workloads with mgr, when set describes a discovery.
func SetupWorkloads(mgr ctrl.Manager, set *descriptor.Set, s WorkloadSetup) error {
	if !Enabled(set) {
		return nil
	}
	opts, unavailable := s.Options, s.Unavailable
	if opts == nil && unavailable == nil {
		unavailable = errors.New("the controller was started without the options of the discovery workloads")
	}
	w := &workloads{client: mgr.GetClient(), reader: mgr.GetAPIReader(), namespace: s.Namespace, opts: opts, unavailable: unavailable}
	pc := &unstructured.Unstructured{}
	pc.SetGroupVersionKind(api.ProviderConfigGVK)
	err := ctrl.NewControllerManagedBy(mgr).
		For(pc, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Named("discovery-workloads").
		Complete(w)
	if err != nil {
		return fmt.Errorf("discovery workloads: %w", err)
	}
	return nil
}

// Reconcile makes the discovery workload of a ProviderConfig match its spec.discovery.
func (w *workloads) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	pc := &unstructured.Unstructured{}
	pc.SetGroupVersionKind(api.ProviderConfigGVK)
	if err := w.reader.Get(ctx, req.NamespacedName, pc); err != nil {
		// The garbage collector removes the workload of a deleted ProviderConfig, which owns it.
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	spec, err := providerconfig.Spec(pc)
	if err != nil {
		log.FromContext(ctx).Error(err, "discovery workload left unchanged")
		return ctrl.Result{}, nil
	}
	name := workloadName(pc.GetName())
	mode := ""
	if spec.Discovery != nil {
		mode = spec.Discovery.Mode
	}
	if mode != api.DiscoveryOnce {
		if err := w.remove(ctx, &batchv1.Job{}, name); err != nil {
			return ctrl.Result{}, err
		}
	}
	if mode != api.DiscoveryContinuous {
		if err := w.remove(ctx, &appsv1.Deployment{}, name); err != nil {
			return ctrl.Result{}, err
		}
	}
	if mode != "" && w.opts == nil {
		// A ProviderConfig that asks for a discovery which cannot run says so, rather than staying silent.
		return ctrl.Result{}, setDiscovered(ctx, w.client, pc, false, reasonDiscoveryUnavailable, w.unavailable.Error())
	}
	switch mode {
	case api.DiscoveryOnce:
		err = w.ensureJob(ctx, pc, *spec.Discovery, name)
	case api.DiscoveryContinuous:
		err = w.ensureDeployment(ctx, pc, *spec.Discovery, name)
	default:
		return ctrl.Result{}, nil
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: workloadRecheck}, nil
}

// remove deletes a workload of the controller namespace, if it exists.
func (w *workloads) remove(ctx context.Context, obj client.Object, name string) error {
	err := w.reader.Get(ctx, client.ObjectKey{Namespace: w.namespace, Name: name}, obj)
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return client.IgnoreNotFound(w.client.Delete(ctx, obj, client.PropagationPolicy(metav1.DeletePropagationBackground)))
}

// ensureJob runs the Job once per version of the discovery settings: a finished Job stays until they change.
// A new kbridge image does not run it again, because a pass creates again the resources that an operator deleted.
func (w *workloads) ensureJob(ctx context.Context, pc *unstructured.Unstructured, d api.DiscoverySpec, name string) error {
	want := w.job(pc, d, name)
	var got batchv1.Job
	err := w.reader.Get(ctx, client.ObjectKeyFromObject(want), &got)
	switch {
	case apierrors.IsNotFound(err):
		return w.client.Create(ctx, want)
	case err != nil:
		return err
	case got.Annotations[api.AnnotationDiscoveryHash] == want.Annotations[api.AnnotationDiscoveryHash]:
		return nil
	}
	// A Job template cannot change, so a new version of the settings replaces the Job; the next reconcile creates it.
	if err := w.client.Delete(ctx, &got, client.PropagationPolicy(metav1.DeletePropagationBackground)); client.IgnoreNotFound(err) != nil {
		return err
	}
	return fmt.Errorf("replacing discovery Job %s/%s for new settings", w.namespace, name)
}

// ensureDeployment keeps the Deployment in line with the discovery settings.
func (w *workloads) ensureDeployment(ctx context.Context, pc *unstructured.Unstructured, d api.DiscoverySpec, name string) error {
	want := w.deployment(pc, d, name)
	var got appsv1.Deployment
	err := w.reader.Get(ctx, client.ObjectKeyFromObject(want), &got)
	switch {
	case apierrors.IsNotFound(err):
		return w.client.Create(ctx, want)
	case err != nil:
		return err
	case got.Annotations[api.AnnotationDiscoveryHash] == want.Annotations[api.AnnotationDiscoveryHash]:
		return nil
	}
	got.Annotations = want.Annotations
	got.Labels = want.Labels
	got.Spec = want.Spec
	return w.client.Update(ctx, &got)
}

// job builds the Job of a ProviderConfig in Once mode.
func (w *workloads) job(pc *unstructured.Unstructured, d api.DiscoverySpec, name string) *batchv1.Job {
	tmpl := w.podTemplate(pc, d, false)
	tmpl.Spec.RestartPolicy = corev1.RestartPolicyNever
	return &batchv1.Job{
		// The image is left out of the version, so that an upgrade of kbridge does not run the Job again.
		ObjectMeta: w.meta(pc, name, tmpl.Labels, []any{tmpl.Annotations, tmpl.Spec.Containers[0].Args}),
		Spec:       batchv1.JobSpec{BackoffLimit: ptr[int32](3), Template: tmpl},
	}
}

// deployment builds the Deployment of a ProviderConfig in Continuous mode.
func (w *workloads) deployment(pc *unstructured.Unstructured, d api.DiscoverySpec, name string) *appsv1.Deployment {
	tmpl := w.podTemplate(pc, d, true)
	return &appsv1.Deployment{
		ObjectMeta: w.meta(pc, name, tmpl.Labels, tmpl),
		Spec: appsv1.DeploymentSpec{
			Replicas: ptr[int32](1),
			Selector: &metav1.LabelSelector{MatchLabels: tmpl.Labels},
			// Two passes at once would only race to create the same resources.
			Strategy: appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType},
			Template: tmpl,
		},
	}
}

// meta names a workload, ties it to its ProviderConfig and records the version it runs: another version replaces or updates it.
func (w *workloads) meta(pc *unstructured.Unstructured, name string, labels map[string]string, version any) metav1.ObjectMeta {
	raw, _ := json.Marshal(version)
	sum := sha256.Sum256(raw)
	return metav1.ObjectMeta{
		Name: name, Namespace: w.namespace, Labels: labels,
		Annotations: map[string]string{api.AnnotationDiscoveryHash: hex.EncodeToString(sum[:])},
		OwnerReferences: []metav1.OwnerReference{{
			APIVersion: api.ProviderConfigGVK.GroupVersion().String(), Kind: api.ProviderConfigKind,
			Name: pc.GetName(), UID: pc.GetUID(), Controller: ptr(true),
		}},
	}
}

// podTemplate runs kbridge discover with the image, identity and descriptors of the controller.
func (w *workloads) podTemplate(pc *unstructured.Unstructured, d api.DiscoverySpec, watch bool) corev1.PodTemplateSpec {
	args := append([]string{"discover"}, w.opts.Args...)
	args = append(args, "--namespace="+w.namespace, "--provider-config="+pc.GetName(), "--apply")
	if watch {
		args = append(args, "--watch")
	}
	// The settings take part in the hash, so that a Job runs again when they change.
	settings, _ := json.Marshal(d)
	labels := map[string]string{
		"app.kubernetes.io/name": "kbridge-discover", "app.kubernetes.io/part-of": "kbridge",
		// The workload name fits in a label value, and keeps the selectors of two Deployments apart.
		"app.kubernetes.io/instance": workloadName(pc.GetName()),
	}
	return corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Labels: labels, Annotations: map[string]string{"kbridge.io/discovery": string(settings)}},
		Spec: corev1.PodSpec{
			ServiceAccountName: w.opts.ServiceAccount,
			ImagePullSecrets:   w.opts.ImagePullSecrets,
			SecurityContext:    w.opts.PodSecurityContext,
			Volumes:            w.opts.Volumes,
			NodeSelector:       w.opts.NodeSelector,
			Tolerations:        w.opts.Tolerations,
			Affinity:           w.opts.Affinity,
			PriorityClassName:  w.opts.PriorityClassName,
			Containers: []corev1.Container{{
				Name: "discover", Image: w.opts.Image, ImagePullPolicy: w.opts.ImagePullPolicy, Args: args,
				Env: w.opts.Env, EnvFrom: w.opts.EnvFrom, VolumeMounts: w.opts.VolumeMounts,
				SecurityContext: w.opts.SecurityContext,
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("10m"), corev1.ResourceMemory: resource.MustParse("32Mi")},
					Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("500m"), corev1.ResourceMemory: resource.MustParse("256Mi")},
				},
			}},
		},
	}
}

// workloadName derives a valid name from the ProviderConfig name, which may be longer than a label allows.
func workloadName(pc string) string {
	const prefix = "kbridge-discover-"
	if len(prefix)+len(pc) <= 63 {
		return prefix + pc
	}
	sum := sha256.Sum256([]byte(pc))
	// The hash keeps two long names apart once cut.
	return fmt.Sprintf("%s%s-%s", prefix, pc[:63-len(prefix)-9], hex.EncodeToString(sum[:])[:8])
}

// ptr returns a pointer to v.
func ptr[T any](v T) *T { return &v }
