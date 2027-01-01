// Package loadtest measures how kbridge behaves with many managed objects. It has two parts.
//
// The fake provider API (FakeAPI) is an in-memory REST API over TLS for one kind, Item. It adds an artificial latency
// to each request, answers 429 with Retry-After above a quota per second, injects 503 at a seeded rate, and counts
// its requests by method and status, per second, and the live objects.
//
// The descriptor set (WriteDescriptors) is a self-hosted provider and an Item resource generated from the templates of
// testdata, so that the rate limit and the drift interval change from one run to the next. The scenario runner is in
// the test files behind the build tag "load"; it runs the controller in-process with envtest and is never part of
// the normal test run.
//
// Limits of this harness, as they are today:
//   - the controller, envtest (kube-apiserver and etcd), the fake API and the load generator run on one machine, so the
//     CPU and memory figures are indicative and compete with the other processes of that machine;
//   - the CPU time counts only the test process: the envtest children are separate processes and are not included;
//   - there is no container memory limit, so no out-of-memory behaviour is observed;
//   - the Kubernetes API server is one local process with one etcd, with no network latency and no multi-replica
//     behaviour;
//   - the rates are the requests received by the fake API, bucketed by second, and a window's mean divides its count by
//     its exact length while its first and last second count whole.
package loadtest
