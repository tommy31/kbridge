# qBittorrent

The `qbittorrent` provider manages the preferences of a qBittorrent instance. It covers the port of the incoming connections and its forwarding by the router.

The descriptor uses the Web API of qBittorrent.

## Setup

These five steps go from the chart to a fixed port. Replace the example values with yours before you paste each block.

### 1. Install the provider

The chart installs the CRDs and the controllers of the providers that `providers` lists. On a release that already runs, name every provider you use : the value replaces the list.

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.8.0 \
  --namespace kbridge --create-namespace --set 'providers={qbittorrent}'
```

[Installing with Helm](helm.md) has the other values.

### 2. Store the credentials

The API key goes in a Secret of the controller namespace.

```bash
# The API key goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs QBITTORRENT_KEY
printf '%s' "$QBITTORRENT_KEY" | kubectl -n kbridge create secret generic qbittorrent-api-key --from-file=token=/dev/stdin
unset QBITTORRENT_KEY
```

### 3. Create the ProviderConfig

The `ProviderConfig` names the Secret, and `allowedNamespaces` lists the namespaces whose resources may use it. Save this file, set its values, then apply it with `kubectl apply -f` :

```yaml
# The endpoint is the HTTPS address of the qBittorrent Web UI followed by /api/v2.
# The API key comes from the Secret kbridge/qbittorrent-api-key (key token).
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: qbittorrent
spec:
  provider: qbittorrent
  allowedNamespaces: [web]
  endpoint: https://qbittorrent.example.internal/api/v2
  credentials:
    source: Secret
    secretRef:
      name: qbittorrent-api-key
```

### 4. Set the port

The namespace must be one that the `ProviderConfig` allows.

```bash
kubectl create namespace web
```

Save this manifest as `qbittorrent-preferences.yaml`, with your own port :

```yaml
# The preferences exist once: the first sync takes them over, and the fields left out keep their value.
# Deleting the resource leaves them as they are.
apiVersion: config.qbittorrent.kbridge.io/v1alpha1
kind: Preferences
metadata:
  name: preferences
  namespace: web
spec:
  providerConfigRef: qbittorrent
  forProvider:
    listenPort: 51413
    upnp: false
```

```bash
kubectl apply -f qbittorrent-preferences.yaml
```

### 5. Check the result

```bash
kubectl -n web get preferences.config.qbittorrent.kbridge.io
```

```text
NAME          READY   SYNCED   EXTERNAL-NAME   AGE
preferences   True    True     preferences     30s
```

`SYNCED` says that the last sync succeeded, and `READY` that the object exists. When one stays `False`, the reason is in the conditions, which [Status](operating.md#status) lists :

```bash
kubectl -n web describe preferences.config.qbittorrent.kbridge.io preferences
```

## Prerequisites

- qBittorrent 5.2.0 or later. Earlier versions only know the session cookie of a login, which kbridge does not use.
- An API key. A session of the Web UI creates one with `POST /api/v2/app/rotateAPIKey`, which answers `{"apiKey": "qbt_..."}`. The key gives every right of the Web API and does not expire.
- HTTPS with a trusted certificate, or one of the choices of [Self-hosted APIs](operating.md#self-hosted-apis).
- A host name that qBittorrent accepts. With the validation of the `Host` header on, the name of the endpoint must be in the server domains of the Web UI options, or qBittorrent answers 401.

## Preferences fields

`Preferences.config.qbittorrent.kbridge.io`

| Field | Required | Description |
|---|---|---|
| `listenPort` | no | Port of the incoming connections, from 1 to 65535. Setting it turns off the choice of a random port at each start. |
| `upnp` | no | Ask the router to forward the port, with UPnP or NAT-PMP. |

The preferences exist once. The first sync takes them over and applies the fields of the spec. A field left out keeps its value, like every preference that the kind does not cover. Deleting the resource leaves the preferences as they are, because the API has no call that resets them.

Keep one `Preferences` resource for each `ProviderConfig` : two would overwrite each other.

kbridge compares the spec with the configured port. qBittorrent has no call that reports the port it listens on.

## A port that a VPN forwards

A VPN that forwards a port often changes it at each connection. kbridge writes the port of the spec and reverts a change made in qBittorrent. It does not read the port from the VPN : whatever learns it must write it in the spec, with `kubectl patch` or through the `TorrentPort` type below.

### `kro/torrent-port-rgd.yaml`

With [kro](composing-with-kro.md), this definition gives a `TorrentPort` type that holds the port alone and reports the one in place.

```yaml
# This TorrentPort API sets the port of the incoming connections of qBittorrent, and reports the one in place.
# Whatever learns the port that a VPN forwards can then write it in an instance, with kubectl patch for example.
apiVersion: kro.run/v1alpha1
kind: ResourceGraphDefinition
metadata:
  name: torrent-port
spec:
  schema:
    apiVersion: v1alpha1
    kind: TorrentPort
    spec:
      listenPort: integer | required=true minimum=1 maximum=65535 description="Port of the incoming connections"
    status:
      listenPort: ${preferences.status.atProvider.listenPort}
  resources:
    - id: preferences
      template:
        apiVersion: config.qbittorrent.kbridge.io/v1alpha1
        kind: Preferences
        metadata:
          name: ${schema.metadata.name}
          namespace: ${schema.metadata.namespace}
        spec:
          providerConfigRef: qbittorrent
          forProvider:
            listenPort: ${schema.spec.listenPort}
            upnp: false
```

### `kro/torrent-port.yaml`

An instance of the type. A script that learns the forwarded port changes `spec.listenPort` :

```yaml
# This instance sets the port that the VPN forwards today. Whatever learns a new port patches spec.listenPort.
apiVersion: kro.run/v1alpha1
kind: TorrentPort
metadata:
  name: preferences
  namespace: web
spec:
  listenPort: 51413
```

```bash
kubectl -n web patch torrentport preferences --type merge -p '{"spec":{"port":40123}}'
```

## Identifiers

The external name of the resource is always `preferences`. [Discovery](discovery.md) creates the resource from the preferences in place, and leaves out a random port.
