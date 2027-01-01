# Descriptor reference

Descriptors are YAML files with `apiVersion: kbridge.io/v1alpha1` and one document per file. A `Provider` describes how to reach an API. A `Resource` maps one custom resource kind to the API calls that manage its external object. Unknown fields are errors.

YAML gives a descriptor its structure, and [CEL](https://cel.dev) expressions give it its values : the headers and the body of a request, the condition of a step, the state read from a response and the identifier of the object are all [expressions](#expressions). kbridge validates every descriptor and compiles every expression at startup and in `kbridge validate`, so a broken descriptor never reaches a running controller.

Working examples : [`providers/aws/`](../providers/aws) (XML, SigV4, several calls per operation), [`providers/cloudflare/`](../providers/cloudflare) (JSON, bearer token), [`providers/unifi/`](../providers/unifi) (JSON, names translated to identifiers, read before each update) and [`providers/proxmox/`](../providers/proxmox) (JSON, token header, existence read from a list, writes that wait for a task).

## Provider

```yaml
apiVersion: kbridge.io/v1alpha1
kind: Provider
metadata:
  name: cloudflare
spec:
  endpoint: https://api.cloudflare.com/client/v4
  allowedHosts: ['^api\.cloudflare\.com$']
  encoding: json
  auth:
    type: bearer
  rateLimit:
    rps: 4
    burst: 8
  timeout: 10s
  retryable: [429, 500, 502, 503, 504]
```

| Field | Required | Description |
|---|---|---|
| `metadata.name` | yes | Provider name, referenced by resources and `ProviderConfig`s. Lowercase DNS label. |
| `spec.selfHosted` | no | `true` for an API whose address differs for each installation, such as a UniFi gateway. |
| `spec.endpoint` | no | Base URL used by resources without their own endpoint. HTTPS, no query, no fragment, no trailing slash. May hold `{param}` placeholders. |
| `spec.allowedHosts` | unless `selfHosted` | Regular expressions anchored with `^` and `$`. A request whose host, with its port if any, matches none of them fails before it is sent. |
| `spec.encoding` | yes | `json` or `xml` : the format of request and response bodies. |
| `spec.auth.type` | yes | `bearer`, `header`, `basic` or `awsSigV4`. See [Operating kbridge](operating.md#providerconfig) for the matching Secret keys. |
| `spec.auth.header` | with `header` | Name of the header that carries the Secret's `value`. |
| `spec.rateLimit.rps`, `burst` | yes | Request rate per `ProviderConfig` in each process : the controller and each discovery workload have their own budget. `rps` > 0, `burst` >= 1. See [Operating kbridge](operating.md#sync-cycle). |
| `spec.timeout` | yes | Timeout of one request, at most `5m`. |
| `spec.retryable` | no | HTTP statuses retried with backoff. Any other error status is final until the next sync. |
| `spec.contentMD5` | no | Send a `Content-MD5` header with each body. S3 requires it for some calls. |
| `spec.errorMessage` | no | String expression that builds the error message from `response`. Without it, or when it returns `""`, the message is `HTTP <status>`. |

- `spec.selfHosted` : the `ProviderConfig` then gives the base URL in `spec.endpoint`, requests go to its host only, and the descriptor sets neither `endpoint` nor `allowedHosts`.

## Resource

| Field | Required | Description |
|---|---|---|
| `metadata.name` | yes | Resource name; `provider/name` selects it in `--resources`. |
| `spec.provider` | yes | Name of a `Provider` descriptor. |
| `spec.crd.group` | yes | API group of the generated CRD. Must contain a dot. |
| `spec.crd.version` | yes | `v1`, `v1beta1`, `v1alpha1` style. |
| `spec.crd.kind` | yes | UpperCamelCase kind. The plural is derived from it. |
| `spec.crd.immutable` | no | Top-level `forProvider` properties that cannot change after creation. The CRD enforces it with a validation rule, and kbridge never sends updates for them. |
| `spec.crd.schema` | yes | OpenAPI v3 schema of `spec.forProvider` : an object with properties. |
| `spec.endpoint` | no | Overrides the provider endpoint, for example `https://{bucket}.s3.{region}.amazonaws.com`. |
| `spec.params` | no | Map of placeholder name to expression. Names are identifiers other than `id`. |
| `spec.headers` | no | Map of header name to string expression, sent with every request of the resource. |
| `spec.authParams` | with `awsSigV4` | `service` and `region` expressions for request signing. |
| `spec.secretRefs` | no | `forProvider` fields that name a key of a Kubernetes Secret, for write-only values such as a password. |
| `spec.drift.interval` | no | Time between syncs, at least `30s`. Default `10m`. |
| `spec.drift.policy` | no | Default drift policy of the kind : `Reapply`, `Alert` or `Ignore`. Default `Reapply`. A resource can override it. |
| `spec.operations.read` | yes | `steps` and `observe`. |
| `spec.operations.create` | yes | `steps` and `id`. |
| `spec.operations.update` | when a property is mutable | `steps`. |
| `spec.operations.delete` | yes | `steps`. |
| `spec.discovery` | no | How to list the objects that exist. See [Discovery](#discovery). |

- `spec.secretRefs` : kbridge adds each field to the schema as `{name, key}`, so do not declare it. See [Write-only values](#write-only-values).

### Operations

Each operation runs its steps in order and stops at the first failure.

- `read.observe` is an expression that projects the step results into the shape of `forProvider`. It returns a map, or `null` when the object does not exist. kbridge compares the keys it returns with `forProvider` and stores the map in `status.atProvider`.
- `create.id` is a string expression that returns the external identifier. kbridge stores it in the `kbridge.io/external-name` annotation and exposes it as `id`. Derive it from `spec` when the API allows it : kbridge can then recover the identifier after an interrupted create.
- `update` runs with `changed`, the list of mutable top-level fields that differ, and `observed`, the observed state. Use `when` to send only the calls that `changed` needs.
- `delete` runs with `id` set.

### Step

```yaml
- name: get
  method: GET
  path: /accounts/{account}/r2/buckets/{bucket}
  absentOn: [404]
```

| Field | Required | Description |
|---|---|---|
| `name` | no | Identifier. Named steps store their result in `steps.<name>` for later steps and for `observe` or `id`. |
| `when` | no | Boolean expression. The step is skipped when it returns false. |
| `method` | yes | `GET`, `HEAD`, `POST`, `PUT`, `PATCH` or `DELETE`. |
| `path` | yes | Starts with `/`, with `{param}` placeholders before the query. |
| `headers` | no | Map of header name to string expression, merged over the resource headers. An empty string removes the header. `Authorization`, `Host` and `Content-Length` are reserved. |
| `body` | no | Expression encoded with the provider encoding. `null` sends no body. Not allowed with `GET` or `HEAD`. |
| `form` | no | `true` sends the body as form fields, for a call that takes no JSON or XML document. The body is then a map: a text goes as it is, any other value as JSON. The response still follows the provider encoding. |
| `accept` | no | Error statuses handled as success, for example `404` in a delete. The step result carries the status. |
| `absentOn` | no | Read steps only. These statuses mean the object does not exist : the read stops and reports it absent. |
| `wait` | no | Not in read steps. Holds the step until the asynchronous work its call started is over. See [Asynchronous work](#asynchronous-work). |

- `path` : placeholders are allowed before the query only, and the query is literal, as in `/?versioning`. `{id}` is the external identifier, unavailable in `create`.

A step result is a map :

| Key | Type | Description |
|---|---|---|
| `status` | int | HTTP status. |
| `headers` | map(string, string) | Response headers, lowercase names. |
| `body` | dyn | Decoded body, `null` when empty. |

### Asynchronous work

Some APIs answer a write at once and do the work afterwards, as Proxmox VE does with its tasks. `wait` polls another path until that work is over, so that the next step, and the read that follows, see its result :

```yaml
- method: POST
  path: /nodes/{node}/qemu
  body: '{"vmid": spec.vmid}'
  wait:
    when: type(response.body.data) == string
    params:
      task: string(response.body.data)
    path: /nodes/{node}/tasks/{task}/status
    done: response.body.data.status == "stopped"
    failed: response.body.data.status == "stopped" && response.body.data.exitstatus != "OK"
    message: string(response.body.data.exitstatus)
    interval: 2s
    timeout: 10m
```

| Field | Required | Description |
|---|---|---|
| `when` | no | Boolean expression on the response of the step. The wait is skipped when it returns false, for a call that started nothing. |
| `params` | no | Map of placeholder name to string expression on the response of the step, such as a task identifier. Names differ from the resource `params` and from `id`. |
| `path` | yes | Path of the `GET` request of each poll, with the placeholders of the resource and of `params`. |
| `done` | yes | Boolean expression on the response of a poll. The step ends when it returns true. |
| `failed` | no | Boolean expression on the response of a poll, checked before `done`. The step fails when it returns true. |
| `message` | no | String expression that builds the error of a failed wait from the response of the poll. |
| `interval` | yes | Time between two polls. The first poll follows the call at once. |
| `timeout` | yes | Longest wait, at least `interval` and at most `30m`. The step fails after it. |

In these expressions `response` is a step result : the one of the step for `when` and `params`, the one of the poll for `done`, `failed` and `message`. A poll counts in the rate limit, and its errors fail the step like those of any call. `secrets` is not available in a wait.

A waiting step holds one worker of its kind, so `--workers` bounds how many objects of a kind wait at once. When the wait times out or kbridge stops, the work goes on in the API : derive `create.id` from the spec, so that the next sync finds the object instead of creating it again.

### Placeholders

Endpoint and path placeholders take their value from `params`, or from `id` in paths. kbridge checks every value before it builds the URL :

- endpoint values must be lowercase DNS labels, so that a spec value cannot redirect requests to another host;
- path values are percent-encoded, and empty, `.` and `..` values are rejected.

### Write-only values

Some APIs take a value they never return, such as the value of a Cloudflare Secrets Store secret. Such a value must not sit in the spec, where anyone who reads the resource would see it. `secretRefs` lists the `forProvider` fields that point to it instead :

```yaml
spec:
  secretRefs: [valueSecretRef]
  operations:
    create:
      steps:
        - method: POST
          path: /secrets
          body: '{"name": spec.name, "value": secrets.valueSecretRef}'
```

The resource then sets `valueSecretRef: {name: api-key, key: value}`. On every sync, the controller reads that key from the Secret `api-key` of the namespace of the resource, and only if the Secret carries the annotation `kbridge.io/allow-export: "true"`. It records the version of the Secret in `status.secretVersions`, never the value, and calls `update` with the field in `changed` when the version differs. The read does not use a cache, so a new value is sent at the next sync, after at most the drift interval.

kbridge cannot see a change of the value made outside it, since the API does not return the value. Deleting the resource does not read the Secret.

### Discovery

`discovery` lists the external objects of a kind, so that kbridge can [create a managed resource](discovery.md) for each. kbridge reads each listed object that has no managed resource with `operations.read`, then builds its spec from `observed`. With a `scope`, every scope is listed before any object is read.

```yaml
spec:
  discovery:
    steps:
      - name: list
        method: GET
        path: /storage
    items: 'steps.list.body.data.map(s, {"name": s.storage})'
    forProvider: '{"name": spec.name, "type": observed.type}'
```

| Field | Required | Description |
|---|---|---|
| `steps` | yes | Calls that list the objects. They cannot wait for asynchronous work nor use `secrets`. |
| `items` | yes | List with one map per object, from `steps`. The map is the `spec` that the read of the object gets : give it the fields that `params` and `observe` use. |
| `id` | no | External name of the object, from `spec`, the item. Default : `create.id`. Needed when the API assigns the identifier. |
| `forProvider` | yes | `spec.forProvider` of the resource, from `observed`, `spec` and `id`. `null` leaves the object out. |
| `name` | no | Name of the resource. Default : `id`. kbridge lowercases it and replaces the characters that a resource name cannot hold. |
| `scope.items` | with `scope` | List of maps. The listing runs once for each, with the map as `spec` : one zone or one region at a time, for example. |
| `scope.steps` | no | Calls that `scope.items` reads. |
| `endpoint` | no | Endpoint of the listing when it differs from the one of the resource. Not for a self-hosted provider. |

- `forProvider` must be valid for the CRD schema : leave out the fields that are unset.

kbridge does not follow pages : ask for the largest page the API allows.

## ResourceTest

Test cases of one resource, run by `kbridge test` and by `make test`. The file sits anywhere under the descriptors directory; the shipped ones are in `providers/<provider>/tests/`.

| Field | Required | Description |
|---|---|---|
| `spec.resource` | yes | `provider/name` of the tested resource. |
| `spec.endpoint` | for a self-hosted provider | Endpoint of the `ProviderConfig`. |
| `spec.config` | no | Values of the `ProviderConfig`, the `config` of expressions, shared by every case. |
| `spec.cases[].name` | yes | Unique name. `--run` matches `provider/resource: name`. |
| `spec.cases[].operation` | yes | `read`, `create`, `update`, `delete`, `sync` or `discover`. |
| `spec.cases[].spec` | no | `spec.forProvider` of the resource. |
| `spec.cases[].id` | no | External name the resource already has. |
| `spec.cases[].secrets` | no | Values of the `secretRefs` fields. Use dummy values. |
| `spec.cases[].changed`, `observed` | no | Inputs of an `update`. |
| `spec.cases[].calls[].expect` | yes | Expected request : `method` and `path` (escaped, with the query), and optional checks. |
| `spec.cases[].calls[].respond` | yes | `status`, `headers` and `body`. A string body is sent as is, for example an XML document; any other body is encoded in the provider encoding. |
| `spec.cases[].want` | no | Expected outcome. Without `error`, the operation must succeed. |

- `operation` : `discover` lists the objects and reads each one. `sync` reads, creates when absent, compares, updates the mutable fields that differ and reads again, as one controller sync under `Reapply`. It fails when an immutable field differs or a field still differs after the update.
- `expect` optionally takes `host`, `headers` (an empty value means absent), `body` (the whole decoded body; for a form, a map of its fields as texts) or `bodyContains` (keys that must be present, recursively).
- `want` takes `id` (create, sync), `observed` or `absent` (read, sync), `changed` (sync), `discovered` (discover : a list of `id`, `name`, `forProvider` or `error`, in order), or `error`, a substring of the expected error.

The calls must happen in order, and all of them : an unexpected request or a missing call fails the case. Credentials are fixed : the bearer token and header value are `test-token`, basic authentication uses `test-user` and `test-password`, and SigV4 signs with the key `AKIDTEST`.

## Expressions

Expressions use [CEL](https://cel.dev), the Common Expression Language. Kubernetes uses the same language for the validation rules of a CRD and for admission policies, so its syntax is familiar to anyone who wrote one.

CEL is what lets a descriptor replace Go code :

- An expression only computes a value from its variables. It cannot open a connection, read a file or keep state, so a descriptor reaches the API through its declared steps and nothing else.
- kbridge type-checks every expression when it loads the descriptor. A mistyped field or a wrong type stops the controller at startup, and `kbridge validate` reports it before that.
- The evaluation cost of an expression is bounded, so an expression cannot stall a sync.

| Variable | Type | Available | Content |
|---|---|---|---|
| `spec` | map | everywhere | `spec.forProvider` of the resource. |
| `meta` | map | everywhere | `name`, `namespace`, `uid`, `generation`, `labels`, `annotations` of the resource. |
| `config` | map | everywhere | `spec.values` of the `ProviderConfig`. |
| `id` | string | everywhere | External identifier; empty before it is known. |
| `steps` | map | steps, `observe`, `id` | Results of the named steps already run in the current operation. |
| `changed` | list(string) | `update` | Mutable fields to converge. |
| `observed` | map | `update` | Observed state before the update. |
| `response` | map | provider `errorMessage`, `wait` | Failed response for `errorMessage`, step or poll result for `wait` : `status`, `headers`, `body`. |
| `secrets` | map(string) | `create` and `update` steps | Value of each `secretRefs` field set in the spec. Validation refuses it anywhere else, so that a value never reaches the status, a URL or another call. |

Extensions : optional values (`spec.?field.orValue(x)`, `?"key": spec.?field` in map literals), the string and list libraries, two-variable comprehensions (`transformList`, `transformMap`, `transformMapEntry`), `toList(x)`, `merge(a, b)`, `urlEncode(s)` and `urlDecode(s)`. `toList` returns lists unchanged, `[]` for `null`, and wraps any other value in a list. `merge` returns the entries of the map `a` with those of `b` on top, without descending into nested maps : an update of an API that replaces whole objects uses it to send back the fields the spec does not hold. `urlEncode(s)` percent-encodes a string, with `%20` for a space, for the APIs that take an encoded value inside a body field, and `urlDecode(s)` reverses it.

### Codecs

JSON numbers without a fraction decode as integers. XML bodies encode from a map with a single root key. Lists become repeated elements and map keys are written in sorted order. XML decoding gives :

- text elements as strings;
- empty elements as `{}`;
- repeated elements as lists, but a single occurrence as a plain value. Wrap such elements with `toList()`.
