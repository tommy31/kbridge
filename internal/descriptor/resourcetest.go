package descriptor

import (
	"fmt"
	"slices"
	"strings"
)

// KindResourceTest is the kind of the documents that test a resource descriptor.
const KindResourceTest = "ResourceTest"

// TestOperation is the resource operation a test case runs.
type TestOperation string

// Operations a test case can run. sync reads, creates when absent, then updates the fields
// that differ, as the controller does.
const (
	TestRead   TestOperation = "read"
	TestCreate TestOperation = "create"
	TestUpdate TestOperation = "update"
	TestDelete TestOperation = "delete"
	TestSync   TestOperation = "sync"
)

// ResourceTest holds test cases for one resource descriptor: the HTTP calls an operation
// should make, the responses to give them and the result to reach.
type ResourceTest struct {
	Header
	Spec ResourceTestSpec `json:"spec"`

	source string
}

// ResourceTestSpec is the body of a ResourceTest document.
type ResourceTestSpec struct {
	// Resource is the provider/name key of the tested descriptor.
	Resource string `json:"resource"`
	// Config stands for the values of the ProviderConfig, shared by every case.
	Config map[string]string `json:"config,omitempty"`
	Cases  []TestCase        `json:"cases"`
}

// TestCase runs one operation against scripted HTTP calls.
type TestCase struct {
	Name      string        `json:"name"`
	Operation TestOperation `json:"operation"`
	// Spec stands for spec.forProvider of the resource.
	Spec map[string]any `json:"spec,omitempty"`
	// ID is the external name the resource already has.
	ID string `json:"id,omitempty"`
	// Secrets gives the values of the secretRefs fields.
	Secrets map[string]string `json:"secrets,omitempty"`
	// Changed and Observed feed an update operation.
	Changed  []string       `json:"changed,omitempty"`
	Observed map[string]any `json:"observed,omitempty"`
	// Calls lists the expected requests in order, each with the response to give.
	Calls []TestCall `json:"calls"`
	Want  TestWant   `json:"want"`
}

// TestCall pairs an expected request with the response the API gives.
type TestCall struct {
	Expect  TestRequest  `json:"expect"`
	Respond TestResponse `json:"respond"`
}

// TestRequest describes an expected request. Headers and bodyContains check a subset; body
// checks the whole decoded body. A field left out is not checked.
type TestRequest struct {
	Method       string            `json:"method"`
	Host         string            `json:"host,omitempty"`
	Path         string            `json:"path"`
	Headers      map[string]string `json:"headers,omitempty"`
	Body         any               `json:"body,omitempty"`
	BodyContains any               `json:"bodyContains,omitempty"`
}

// TestResponse is a scripted API response. A string body is sent as is; any other body is
// encoded in the encoding of the provider.
type TestResponse struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    any               `json:"body,omitempty"`
}

// TestWant is the expected result. Error is a substring of the expected error; without it,
// the operation must succeed.
type TestWant struct {
	ID       string         `json:"id,omitempty"`
	Observed map[string]any `json:"observed,omitempty"`
	Absent   bool           `json:"absent,omitempty"`
	Changed  []string       `json:"changed,omitempty"`
	Error    string         `json:"error,omitempty"`
}

// Source returns the file the test was read from.
func (rt *ResourceTest) Source() string { return rt.source }

// validate checks the test against the descriptor it names.
func (rt *ResourceTest) validate(resources map[string]*Resource) problems {
	var p problems
	p.header(rt.Header)
	r := resources[rt.Spec.Resource]
	if r == nil {
		p.add("spec.resource", "unknown resource %q", rt.Spec.Resource)
	}
	if len(rt.Spec.Cases) == 0 {
		p.add("spec.cases", "at least one case is required")
	}
	for i := range rt.Spec.Cases {
		c := &rt.Spec.Cases[i]
		at := fmt.Sprintf("spec.cases[%d]", i)
		if strings.TrimSpace(c.Name) == "" {
			p.add(at+".name", "is required")
		}
		if slices.IndexFunc(rt.Spec.Cases, func(o TestCase) bool { return o.Name == c.Name }) != i {
			p.add(at+".name", "duplicate case %q", c.Name)
		}
		p.testCase(at, c, r)
	}
	return p
}

// testCase checks the operation, the inputs and the expectations of one case.
func (p *problems) testCase(path string, c *TestCase, r *Resource) {
	op := c.Operation
	if !slices.Contains([]TestOperation{TestRead, TestCreate, TestUpdate, TestDelete, TestSync}, op) {
		p.add(path+".operation", "must be read, create, update, delete or sync")
	}
	if (len(c.Changed) > 0 || c.Observed != nil) && op != TestUpdate {
		p.add(path, "changed and observed only apply to update")
	}
	if c.Want.ID != "" && op != TestCreate && op != TestSync {
		p.add(path+".want.id", "only applies to create and sync")
	}
	if (c.Want.Observed != nil || c.Want.Absent) && op != TestRead && op != TestSync {
		p.add(path+".want", "observed and absent only apply to read and sync")
	}
	if len(c.Want.Changed) > 0 && op != TestSync {
		p.add(path+".want.changed", "only applies to sync")
	}
	for k := range c.Secrets {
		if r != nil && !slices.Contains(r.Spec.SecretRefs, k) {
			p.add(path+".secrets."+k, "not a secretRefs field of %s", r.Key())
		}
	}
	for i, call := range c.Calls {
		at := fmt.Sprintf("%s.calls[%d]", path, i)
		if !slices.Contains(methods, call.Expect.Method) {
			p.add(at+".expect.method", "must be one of %s", strings.Join(methods, ", "))
		}
		if !strings.HasPrefix(call.Expect.Path, "/") {
			p.add(at+".expect.path", "must start with /")
		}
		if call.Respond.Status < 100 || call.Respond.Status > 599 {
			p.add(at+".respond.status", "invalid HTTP status %d", call.Respond.Status)
		}
	}
}
