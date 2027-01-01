# Writing a provider

This guide explains how to describe a new resource kind, or a whole new API, with descriptors. A descriptor is a YAML file whose values are [CEL](https://cel.dev) expressions, so adding a kind needs no Go code. The field-by-field reference is in [descriptor-reference.md](descriptor-reference.md).

## With an AI assistant

You are not a developer, but you want kbridge to manage an API : give the prompt below to an AI assistant, such as Claude, with the documentation of the API at hand. The assistant asks you what it needs to know, then writes the descriptors, their tests and an example resource.

Two things make the result better :

- An assistant that can open web pages reads the kbridge reference by itself. Otherwise it asks you to paste the pages it needs.
- An assistant that can run commands, or you with Docker, can check the files with the two commands at the end of the prompt.

Never give the assistant a real token or password. It needs the name of the header that carries the credential, not its value.

```text
You are going to write a kbridge provider for an API that I will name.

# What kbridge is

kbridge is a Kubernetes controller that manages objects of an external HTTP API as
Kubernetes custom resources. It has no code specific to an API. Everything it knows
about an API comes from YAML files called descriptors, whose values are CEL
expressions:

- A Provider descriptor says how to reach the API: base URL, allowed hosts,
  body encoding (json or xml), authentication (bearer, header, basic or awsSigV4),
  rate limit, timeout, statuses to retry, and how to build an error message.
- A Resource descriptor maps one kind of object to the API. It declares the schema
  of the custom resource, the fields that cannot change after creation, and four
  operations made of HTTP steps: read (with an `observe` expression that returns the
  current state in the shape of the spec), create (with an `id` expression), update
  and delete. An optional `discovery` section lists the objects that already exist.
- A ResourceTest describes test cases in YAML: a spec, the HTTP calls kbridge must
  make, the responses the API gives, and the expected result. The tests run without
  a cluster and without an account on the API.

From a Resource descriptor, kbridge generates the CRD. For each custom resource it
reads the external object, creates it if it is missing, compares the observed state
with the spec, and updates the fields that differ. Credentials never appear in a
descriptor: at run time they come from a Kubernetes Secret named by a ProviderConfig.

# What to read before writing anything

Read these pages in full. They are the source of truth for every field name and
every rule. If you cannot open them, stop and ask me to paste them. Do not write a
descriptor from memory or by analogy with another tool.

- https://raw.githubusercontent.com/tommy31/kbridge/main/docs/descriptor-reference.md
- https://raw.githubusercontent.com/tommy31/kbridge/main/docs/writing-a-provider.md
- https://raw.githubusercontent.com/tommy31/kbridge/main/docs/operating.md

Then read one shipped provider that resembles my API, with its tests:

- JSON API, token in a header, one call per operation:
  https://raw.githubusercontent.com/tommy31/kbridge/main/providers/cloudflare/provider.yaml
  https://raw.githubusercontent.com/tommy31/kbridge/main/providers/cloudflare/r2-bucket.yaml
  https://raw.githubusercontent.com/tommy31/kbridge/main/providers/cloudflare/tests/r2-bucket.yaml
- Self-hosted application whose address differs for each installation, with names
  translated to identifiers: the files of providers/unifi in the same repository.
- API that reports existence only through a list, or that answers something other
  than 404 for a missing object: providers/proxmox/storage.yaml.
- XML API or signed requests: providers/aws/s3-bucket.yaml.

# How to work with me

I may not be a developer. Ask short questions in plain language, a few at a time,
and tell me where I can find each answer. Work in this order.

Step 1. Understand the API. Ask me:
- the name of the product and a link to its API documentation, or ask me to paste
  the relevant pages or an OpenAPI file;
- whether the API is a public service with one address for everyone, or software
  that I host at my own address;
- how a request is authenticated: which header or scheme carries the credential.
  Never ask for the credential itself;
- which objects I want to manage, and for each one which settings matter to me.
  Propose a short list of fields and let me cut it. A small resource that works is
  better than a complete one.

Step 2. For each object, establish from the documentation, and confirm with me when
it is unclear:
- the call that reads one object and how the API reports that it does not exist;
- whether the object can be found from a name I choose, or only from an identifier
  the API assigns;
- the call that creates it and what it returns;
- which fields can change later and which call changes them;
- the call that deletes it, and its answer when the object is already gone;
- the rate limit of the API and the statuses that are worth a retry;
- values the API never returns, such as a password. They become `secretRefs`.

When the documentation does not answer, say so and ask me to run one read-only
request and paste the answer with the secrets removed. Do not guess the shape of a
response.

Step 3. Show me a short plan before writing: the provider name, each resource with
its kind and API group (the shipped ones follow `<area>.<provider>.kbridge.io`), its
fields, the immutable ones, and how each operation maps to a call. Wait for my
agreement.

Step 4. Write the files, each one complete and in its own code block, under its
path:
- providers/<provider>/provider.yaml
- providers/<provider>/<resource>.yaml, one per kind
- providers/<provider>/tests/<resource>.yaml, with at least: a create, a read of an
  existing object, a read of a missing object, a sync that updates one field, a
  delete, and an API error
- docs/examples/<provider>-<resource>.yaml, an example custom resource
- the Secret and the ProviderConfig I must create, with placeholders for the values

Step 5. Check. The image of kbridge holds the command-line tool. From the folder
that contains `providers/`, these commands validate the descriptors and run the
tests:

docker run --rm -v "$PWD/providers:/providers:ro" ghcr.io/tommy31/kbridge:latest \
  validate --descriptors /providers
docker run --rm -v "$PWD/providers:/providers:ro" ghcr.io/tommy31/kbridge:latest \
  test --descriptors /providers --resources <provider>/<resource>

Run them if you can. Otherwise ask me to run them and paste the output. Fix every
error and repeat until both pass. Do not tell me the provider is ready before that.

# Rules

- Use only fields, functions and variables that the descriptor reference documents.
  When something you need is not there, tell me: it may need a change in kbridge.
- `observe` returns exactly the managed fields, with the names, shapes and types of
  the spec. Leave out a field the API does not return reliably, and supply the
  default the API applies when it omits a value. A mismatch here makes kbridge
  rewrite the object at every sync.
- Derive `create.id` from the spec when the API lets a read find the object by a
  name I choose. kbridge can then detect an existing object and recover from an
  interrupted create.
- List in `crd.immutable` every field the API cannot change after creation.
- Keep `allowedHosts` as narrow as the API allows. It stops a spec from sending the
  credentials to another host.
- Accept the "not found" answer on delete, so that deleting twice succeeds.
- Read the Pitfalls section of writing-a-provider.md again before you finish.
- Never put a real credential, address or account identifier in a file. Use
  placeholders and tell me which ones to replace.

# When you are done

Give me a summary in plain language: what each resource manages, what it does not
manage, what you could not confirm from the documentation, and what I should try
first on a test object before I trust it. Then explain how to propose the provider
to the project: the files go in a pull request on
https://github.com/tommy31/kbridge, or in an issue with the files attached.

Start by asking me which API I want to manage.
```

The descriptors ship in the kbridge image, so a new provider runs once the project has merged it. Review the files before you propose them, or ask for a review in the issue : the assistant can misread the documentation of an API, and the tests only prove that the descriptor does what its author expected.

## 1. Study the API

Before writing YAML, answer these questions from the API documentation :

| Question | Where it goes |
|---|---|
| Which call reads one object, and how does it report "not found"? | `read` steps, `absentOn` |
| Can that call find the object from spec fields, such as a name, or only from an identifier assigned by the provider? | `params`, see [Identifiers](#identifiers) |
| Which call creates the object, and what does it return? | `create` steps, `create.id` |
| Which fields can change later, and which call changes each one? | `crd.immutable`, `update` steps |
| Which call deletes the object, and is "not found" a success there? | `delete` steps, `accept` |
| Which statuses are transient? What rate limit applies? | provider `retryable`, `rateLimit` |

## 2. Write or reuse the Provider

One `Provider` serves every resource kind of an API. Keep `allowedHosts` as narrow as the API allows : it stops a crafted spec from sending credentials to another host.

## 3. Write the Resource

Start from the closest shipped descriptor :

- [`providers/cloudflare/r2-bucket.yaml`](../providers/cloudflare/r2-bucket.yaml) for a JSON API with one call per operation;
- [`providers/aws/s3-bucket.yaml`](../providers/aws/s3-bucket.yaml) for an XML API, a per-region endpoint, or several calls per operation;
- [`providers/proxmox/storage.yaml`](../providers/proxmox/storage.yaml) for an API that reports existence only through a list.

### Schema

Expose the fields users manage, with the API's own constraints (`pattern`, `enum`, `required`). The API server then rejects invalid specs before any call. List in `crd.immutable` every field that the API cannot change after creation.

### Read and observe

`observe` decides what drift means. Return exactly the managed fields, with the same names, shapes and types as `forProvider` :

```yaml
observe: >-
  {
    "jurisdiction": steps.get.body.result.jurisdiction,
    "storageClass": steps.get.body.result.storage_class
  }
```

- Leave out a field that the API does not echo reliably. The R2 descriptor never compares `locationHint`, which Cloudflare treats as a hint.
- Convert representations : S3 returns tags as a list of `Key`/`Value` pairs, which `transformMapEntry` turns into the map the schema declares.
- Supply the API's implicit default : an S3 bucket that never had versioning returns no status, so `observe` reports `Suspended`.
- Use `absentOn: [404]` on the step that proves existence, and `accept` on steps where an error status means "empty", like S3's `NoSuchTagSet`.

### Create

Send only what the API needs to create the object. kbridge reads the object back, then runs the update operation for any field that still differs. Optional fields go in map literals with `?"key": spec.?field`.

### Update

Write one step per field or group of fields, each guarded by `when` on `changed` :

```yaml
- method: PATCH
  path: /accounts/{account}/r2/buckets/{bucket}
  when: '"storageClass" in changed'
  headers:
    cf-r2-storage-class: spec.storageClass
```

After an update, kbridge reads the object again. If the fields still differ, the resource gets `UpdateIneffective`. That usually means `observe` and `update` disagree on a representation.

### Delete

Accept the "not found" status so that deleting an already deleted object succeeds.

### Discover

`discovery` is optional : it lists the objects that exist, so that an operator can take them over without writing each resource. See the [descriptor reference](descriptor-reference.md#discovery). Leave out the objects that the API defines itself, and those whose spec would miss a required field. A discovered resource must show no drift at its first sync, so build `forProvider` from what `observe` returns.

## Identifiers

kbridge works best when the read can address the object from spec fields, as S3 and R2 buckets do with their name. Then `create.id` is `spec.name`, and kbridge can :

- detect that an object already exists before creating it (`AlreadyExists`);
- recover the identifier when a create is interrupted.

When only the provider assigns the identifier, for example `steps.post.body.id`, the read path needs `{id}`. kbridge then cannot look for an existing object. After an uncertain create, it stops with `CreatePending` rather than risk a duplicate. Many APIs offer a reference field chosen by the client, such as a name or a `ref`, that can be read back. Prefer it when it exists.

## 4. Validate

```bash
./bin/kbridge validate --descriptors providers --resources cloudflare/r2-bucket
```

Validation reports every problem as `file: field path: message`, for example `providers/cloudflare/r2-bucket.yaml: spec.operations.update.steps[0].path: unknown placeholder {acount}`.

## 5. Test

Tests are YAML : a `ResourceTest` document next to the descriptor, under `providers/<provider>/tests/`, lists cases. Each case runs one operation of the real engine against scripted HTTP calls : the request each call must be, and the response the API gives. The tests need no Go toolchain, no cluster and no cloud account. The cases check the paths, headers, encodings and signatures as well as the expressions.

![A ResourceTest gives a spec, scripted calls and an expected result to the real engine, which passes or fails the case without a cluster or an account.](images/resource-test.png)

```yaml
apiVersion: kbridge.io/v1alpha1
kind: ResourceTest
metadata:
  name: r2-bucket
spec:
  resource: cloudflare/r2-bucket
  config: {accountId: acc-1}
  cases:
    - name: sync changes the storage class with a header
      operation: sync
      spec: {name: acme-static, storageClass: InfrequentAccess}
      calls:
        - expect: {method: GET, path: /client/v4/accounts/acc-1/r2/buckets/acme-static}
          respond: {status: 200, body: {success: true, result: {jurisdiction: default, storage_class: Standard}}}
        - expect: {method: PATCH, path: /client/v4/accounts/acc-1/r2/buckets/acme-static, headers: {cf-r2-storage-class: InfrequentAccess}}
          respond: {status: 200, body: {success: true}}
        - expect: {method: GET, path: /client/v4/accounts/acc-1/r2/buckets/acme-static}
          respond: {status: 200, body: {success: true, result: {jurisdiction: default, storage_class: InfrequentAccess}}}
      want: {changed: [storageClass]}
```

Run them :

```bash
./bin/kbridge test --descriptors providers --resources cloudflare/r2-bucket
./bin/kbridge test --descriptors providers --run 'storage class'
```

Copy the responses from the API documentation, or better, from a real call made with a test account : the real API often differs from its documentation, as the [DNS](cloudflare-dns.md#api-behaviour-to-expect) and [R2](cloudflare-r2.md#api-behaviour-to-expect) pages show. Cover at least a create, a read of an existing and of a missing object, a sync that updates a field, a delete, and an API error. `make test` fails when a shipped descriptor has no `ResourceTest`. The [descriptor reference](descriptor-reference.md#resourcetest) lists every field.

The controller behaviour common to every resource, such as drift policies, adoption and deletion, has its own tests in Go and needs nothing from a provider author.

Then regenerate the manifests and run the checks :

```bash
make manifests
make check
```

## Pitfalls

### Conditional maps need `dyn()`

CEL type-checks both branches of a conditional. `cond ? null : {"a": 1}` fails to compile, because `null` and a map have different types. Wrap the map :

```yaml
body: >-
  spec.region == "us-east-1"
    ? null
    : dyn({"CreateBucketConfiguration": {"LocationConstraint": spec.region}})
```

### Single XML elements are not lists

`<TagSet><Tag>…</Tag></TagSet>` decodes `Tag` as a map when there is one tag, and as a list when there are several. Always read repeated elements through `toList()`.

### Header names are lowercase

Response headers are exposed with lowercase names : `steps.head.headers["x-amz-bucket-region"]`.

### Missing objects that are not 404

Some APIs, such as Proxmox VE, answer 500 for an object that does not exist. `absentOn: [500]` would take an outage for a deletion and recreate the object. Read the collection instead, make `observe` return `null` when the object is not in it, and guard the delete with the same list. See [`providers/proxmox/storage.yaml`](../providers/proxmox/storage.yaml).

### Lists in an order of their own

kbridge compares lists in order. When the API returns a set in any order, observe the spec items it holds in spec order, then the items the spec lacks. Only a different set then differs :

```yaml
"content": spec.content.filter(c, c in s.content.split(","))
  + s.content.split(",").filter(c, !(c in spec.content))
```

### Optional spec fields

`spec.field` fails when the field is absent. Use `spec.?field.orValue(default)` or `has(spec.field)` for optional fields.
