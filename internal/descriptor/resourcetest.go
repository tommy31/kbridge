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

// TestSync runs the read, create and update sequence of one controller sync.
const (
	TestRead   TestOperation = "read"
	TestCreate TestOperation = "create"
	TestUpdate TestOperation = "update"
	TestDelete TestOperation = "delete"
	TestSync   TestOperation = "sync"
	// TestDiscover runs the discovery of the resource: the listing calls, then one read per item.
	TestDiscover TestOperation = "discover"
)

// ResourceTest holds the test cases of one resource descriptor.
type ResourceTest struct {
	Header
	Spec ResourceTestSpec `json:"spec"`

	source string
}

// ResourceTestSpec is the body of a ResourceTest document.
type ResourceTestSpec struct {
	// Resource is the provider/name key of the tested descriptor.
	Resource string `json:"resource"`
	// Endpoint stands for the endpoint of the ProviderConfig of a self-hosted provider.
	Endpoint string `json:"endpoint,omitempty"`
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

// TestRequest describes an expected request; a field left out is not checked.
type TestRequest struct {
	Method  string            `json:"method"`
	Host    string            `json:"host,omitempty"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    any               `json:"body,omitempty"`
	// BodyContains checks a subset of the body, where Body checks all of it.
	BodyContains any `json:"bodyContains,omitempty"`
}

// TestResponse is a scripted API response; a string body is sent as is, any other in the encoding of the provider.
type TestResponse struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    any               `json:"body,omitempty"`
}

// TestWant is the expected result; without Error, the operation must succeed.
type TestWant struct {
	ID       string         `json:"id,omitempty"`
	Observed map[string]any `json:"observed,omitempty"`
	Absent   bool           `json:"absent,omitempty"`
	Changed  []string       `json:"changed,omitempty"`
	// Discovered lists the objects a discover case must find, in order.
	Discovered []TestDiscovered `json:"discovered,omitempty"`
	// Error is a substring of the expected error.
	Error string `json:"error,omitempty"`
}

// TestDiscovered is one object a discover case must find.
type TestDiscovered struct {
	ID          string         `json:"id"`
	Name        string         `json:"name,omitempty"`
	ForProvider map[string]any `json:"forProvider,omitempty"`
	// Error is a substring of the error of this object, which the other objects do not prevent.
	Error string `json:"error,omitempty"`
}

// validate checks the test against the descriptor it names.
func (rt *ResourceTest) validate(resources map[string]*Resource) problems {
	var p problems
	p.header(rt.Header)
	r := resources[rt.Spec.Resource]
	if r == nil {
		p.add("spec.resource", "unknown resource %q", rt.Spec.Resource)
	}
	// Only a selected resource is resolved against its provider.
	if r != nil && r.provider != nil && r.provider.Spec.SelfHosted != (rt.Spec.Endpoint != "") {
		p.add("spec.endpoint", "is required for a self-hosted provider, and only for one")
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
	if !slices.Contains([]TestOperation{TestRead, TestCreate, TestUpdate, TestDelete, TestSync, TestDiscover}, op) {
		p.add(path+".operation", "must be read, create, update, delete, sync or discover")
	}
	if op == TestDiscover && r != nil && r.Spec.Discovery == nil {
		p.add(path+".operation", "%s describes no discovery", r.Key())
	}
	if op == TestDiscover && (c.Spec != nil || c.ID != "") {
		p.add(path, "spec and id do not apply to discover, which finds them")
	}
	if c.Want.Discovered != nil && op != TestDiscover {
		p.add(path+".want.discovered", "only applies to discover")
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
		p.method(at+".expect.method", call.Expect.Method)
		if !strings.HasPrefix(call.Expect.Path, "/") {
			p.add(at+".expect.path", "must start with /")
		}
		p.status(at+".respond.status", call.Respond.Status)
	}
}
