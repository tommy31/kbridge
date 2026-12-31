# Home Assistant automations, scripts and scenes

The `home-assistant` provider manages the automations, scripts and scenes of a Home Assistant instance as `Automation`, `Script` and `Scene` resources of the group `automation.homeassistant.kbridge.io`. They stay editable in the interface, where kbridge detects a change as drift.

The descriptors use the calls that the editors of the interface make (`/api/config/<kind>/config/<id>`). Home Assistant does not document them, so a release may change them. They follow the source code of Home Assistant 2026.12. Discovery and reads have run against a real instance of that release; creates, updates and deletes passed scripted test cases only.

## Setup

These five steps go from the chart to a first script. Paste each block after you replace the example values with yours.

### 1. Install the provider

The chart installs the CRDs and the controllers of the providers that `providers` lists. On a release that already runs, name every provider you use : the value replaces the list.

```bash
helm upgrade --install kbridge oci://ghcr.io/tommy31/charts/kbridge --version 0.8.0 \
  --namespace kbridge --create-namespace --set 'providers={home-assistant}'
```

[Installing with Helm](helm.md) has the other values.

### 2. Store the credentials

The token is a long-lived access token of an **administrator**, created in the user profile under *Security > Long-lived access tokens* : the other users cannot reach these calls.

```bash
# The long-lived token goes in the controller namespace and reaches kubectl on its standard input, never on a command line.
read -rs HA_TOKEN
printf '%s' "$HA_TOKEN" | kubectl -n kbridge create secret generic home-assistant-token --from-file=token=/dev/stdin
unset HA_TOKEN
```

### 3. Create the ProviderConfig

The `ProviderConfig` names the Secret, and `allowedNamespaces` lists the namespaces whose resources may use it. Save this file, set its values, then apply it with `kubectl apply -f`:

```yaml
# The endpoint is the HTTPS address of Home Assistant followed by /api.
# The long-lived access token comes from the Secret kbridge/home-assistant-token (key token).
apiVersion: kbridge.io/v1alpha1
kind: ProviderConfig
metadata:
  name: home
spec:
  provider: home-assistant
  allowedNamespaces: [web]
  endpoint: https://home-assistant.example.internal/api
  credentials:
    source: Secret
    secretRef:
      name: home-assistant-token
```

### 4. Create a first script

The namespace must be one that the `ProviderConfig` allows.

```bash
kubectl create namespace web
```

Save this manifest as `home-assistant-script.yaml`, with your own values :

```yaml
# The identifier names the action script.good_night, which an automation can call.
apiVersion: automation.homeassistant.kbridge.io/v1alpha1
kind: Script
metadata:
  name: good-night
  namespace: web
spec:
  providerConfigRef: home
  forProvider:
    id: good_night
    alias: Good night
    icon: mdi:weather-night
    sequence:
      - action: light.turn_off
        target:
          area_id: living_room
      - delay: "00:00:30"
      - action: lock.lock
        target:
          entity_id: lock.front_door
```

```bash
kubectl apply -f home-assistant-script.yaml
```

### 5. Check the result

```bash
kubectl -n web get scripts.automation.homeassistant.kbridge.io
```

```text
NAME         READY   SYNCED   EXTERNAL-NAME   AGE
good-night   True    True     good_night      30s
```

`SYNCED` says that the last sync succeeded, and `READY` that the object exists. When one stays `False`, the reason is in the conditions, which [Status](operating.md#status) lists :

```bash
kubectl -n web describe scripts.automation.homeassistant.kbridge.io good-night
```

## Prerequisites

- HTTPS in front of Home Assistant, such as an Ingress : kbridge never sends a token over plain HTTP. [Self-hosted APIs](operating.md#self-hosted-apis) covers a self-signed certificate.
- `default_config` or `config` in `configuration.yaml`, which serves the editors.
- The default includes : `automation: !include automations.yaml`, `script: !include scripts.yaml` and `scene: !include scenes.yaml`. An automation written elsewhere, such as in a package, is out of reach.

## Automation fields

| Field | Required | Mutable | Description |
|---|---|---|---|
| `id` | yes | no | Identifier, and external name of the resource. The interface uses a timestamp; any text such as `porch_light` works. |
| `alias` | yes | yes | Name shown in the interface. |
| `description` | no | yes | Free text. |
| `mode`, `max` | no | yes | `single`, `restart`, `queued` or `parallel`, and the number of runs of the last two. |
| `triggers`, `conditions`, `actions` | `triggers` and `actions`, unless `useBlueprint` | yes | Lists in the shape that the YAML mode of the editor shows. |
| `variables` | no | yes | Variables of the automation. |
| `useBlueprint` | no | yes | `path` of a blueprint and its `input`, in place of the three lists. |

## Script fields

`id`, `alias`, `description`, `mode`, `max`, `variables` and `useBlueprint` are those of an automation. The `id` holds lowercase letters, digits and underscores, and names the action `script.<id>`.

| Field | Required | Mutable | Description |
|---|---|---|---|
| `sequence` | unless `useBlueprint` | yes | Actions, in the shape that the YAML mode of the editor shows. |
| `icon` | no | yes | Icon, such as `mdi:weather-night`. |
| `fields` | no | yes | Parameters of the script. |

## Scene fields

| Field | Required | Mutable | Description |
|---|---|---|---|
| `id` | yes | no | Identifier, and external name of the resource. |
| `name` | yes | yes | Name shown in the interface. |
| `icon` | no | yes | Icon. |
| `entities` | yes | yes | Map of entity IDs to a `state`, as quoted text, and attributes such as `brightness`. |

## Behaviour to expect

- A field left out is not managed. On an update, kbridge reads the object first and sends back the settings that the spec does not hold.
- Home Assistant keeps the text it receives, so kbridge compares the lists as written. The interface may rewrite one when you save it, for example `platform` to `trigger`: kbridge then reports drift, or restores its own form.
- Home Assistant checks an automation before it stores it. A refused one leaves the resource with `Synced=False` and the message of Home Assistant.
- The specs are plain text in Kubernetes. Keep secrets out of them : `!secret` does not work in a resource.
- kbridge does not turn an automation on or off, which is a state and not a setting.

## Not managed

Devices, entities, areas, labels and helpers such as `input_boolean` are out of reach. Home Assistant changes them through its WebSocket API only, which kbridge does not speak.

A device could not be created from a resource in any case : its integration adds it, often after a pairing or a login. An automation, a script or a scene can still use the devices and entities that exist, by `device_id` or `entity_id`.

## Existing objects

[Discovery](discovery.md) creates the resources of the objects that the editors reach. It leaves out a script whose entity ID was renamed, because its state no longer gives its identifier : set the `kbridge.io/external-name` annotation yourself.

## Examples

These files are in [`docs/examples`](examples/), and the test suite validates each of them against the generated CRDs.

### `home-assistant-automation.yaml`

A light turned on before sunset.

```yaml
# Triggers, conditions and actions are what the YAML mode of the automation editor shows.
apiVersion: automation.homeassistant.kbridge.io/v1alpha1
kind: Automation
metadata:
  name: porch-light
  namespace: web
spec:
  providerConfigRef: home
  forProvider:
    id: porch_light
    alias: Porch light at sunset
    mode: single
    triggers:
      - trigger: sun
        event: sunset
        offset: "-00:15:00"
    conditions:
      - condition: state
        entity_id: person.alice
        state: home
    actions:
      - action: light.turn_on
        target:
          entity_id: light.porch
        data:
          brightness_pct: 60
```

### `home-assistant-script.yaml`

A script that turns the lights off and locks the door.

```yaml
# The identifier names the action script.good_night, which an automation can call.
apiVersion: automation.homeassistant.kbridge.io/v1alpha1
kind: Script
metadata:
  name: good-night
  namespace: web
spec:
  providerConfigRef: home
  forProvider:
    id: good_night
    alias: Good night
    icon: mdi:weather-night
    sequence:
      - action: light.turn_off
        target:
          area_id: living_room
      - delay: "00:00:30"
      - action: lock.lock
        target:
          entity_id: lock.front_door
```

### `home-assistant-scene.yaml`

A scene of two lights.

```yaml
# States are text: quote "on" and "off", which YAML reads as booleans otherwise.
apiVersion: automation.homeassistant.kbridge.io/v1alpha1
kind: Scene
metadata:
  name: movie
  namespace: web
spec:
  providerConfigRef: home
  forProvider:
    id: movie
    name: Movie
    icon: mdi:movie
    entities:
      light.living_room:
        state: "on"
        brightness: 40
      light.kitchen:
        state: "off"
```

### With kro

- [`kro/evening-routine-rgd.yaml`](examples/kro/evening-routine-rgd.yaml): An `EveningRoutine` type : a script and the automation that runs it.
