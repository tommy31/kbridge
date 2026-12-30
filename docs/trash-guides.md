# TRaSH Guides profiles

The [TRaSH Guides](https://trash-guides.info/) publish quality profiles for Sonarr and Radarr, with the custom formats that each profile scores. This page installs them from a list of profiles, and keeps them up to date when the guides change, with kbridge and [kro](composing-with-kro.md) only.

It does what [Configarr](https://configarr.de/) or Recyclarr do for these profiles, with the same selection rules, and each profile and format becomes a kbridge resource that you can read with `kubectl`.

## How it works

```
TRaSH Guides on GitHub ──> 3 Directory resources ──> kro graph ──> CustomFormat and QualityProfile ──> Radarr or Sonarr
```

1. Three [`Directory`](github.md) resources read the custom formats, the format groups and the quality profiles of the guides.
2. A kro graph keeps the profiles you list and works out their formats and their scores.
3. It creates one `CustomFormat` per format and one `QualityProfile` per profile, which kbridge applies to the application.

When the guides change, the `Directory` resources see it at their next sync, within 30 minutes, and the graph updates the resources that the change touches.

On an instance that already has profiles, try the selection on a test instance first, or start with `deletionPolicy: Orphan`.

## Prerequisites

- kro 0.10 or later, installed as [Composing with kro](composing-with-kro.md#example-a-webstorage-api) shows. With `rbac.mode=aggregation`, apply [`rbac.yaml`](examples/kro/rbac.yaml).
- The [`sonarr`](sonarr.md) or [`radarr`](radarr.md) `ProviderConfig` of the instance.
- A [`github`](github.md) `ProviderConfig`. A token without any permission is enough : the guides are public.

## Usage

Install the definition of the application, once per cluster :

```bash
kubectl apply -f docs/examples/kro/radarr-trash-profiles-rgd.yaml
kubectl apply -f docs/examples/kro/sonarr-trash-profiles-rgd.yaml
```

Then list the profiles of one instance :

```yaml
# Two quality profiles of the TRaSH Guides in the Radarr instance of the ProviderConfig "radarr".
# The second one asks a release for 2000 points more than the file it replaces.
apiVersion: kro.run/v1alpha1
kind: RadarrTrashProfiles
metadata:
  name: radarr
  namespace: web
spec:
  providerConfig: radarr
  github: github
  templateUrls:
    - https://raw.githubusercontent.com/TRaSH-Guides/Guides/refs/heads/master/docs/json/radarr/quality-profiles/hd-bluray-web.json
    - https://raw.githubusercontent.com/TRaSH-Guides/Guides/refs/heads/master/docs/json/radarr/quality-profiles/uhd-bluray-web.json
  qualityProfiles:
    - name: UHD Bluray + WEB
      upgrade:
        min_format_score: 2000
```

`SonarrTrashProfiles` takes the same fields :

```yaml
# Two quality profiles of the TRaSH Guides in the Sonarr instance of the ProviderConfig "sonarr".
apiVersion: kro.run/v1alpha1
kind: SonarrTrashProfiles
metadata:
  name: sonarr
  namespace: web
spec:
  providerConfig: sonarr
  github: github
  templateUrls:
    - https://raw.githubusercontent.com/TRaSH-Guides/Guides/refs/heads/master/docs/json/sonarr/quality-profiles/web-1080p.json
    - https://raw.githubusercontent.com/TRaSH-Guides/Guides/refs/heads/master/docs/json/sonarr/quality-profiles/web-2160p.json
```

Follow the result :

```bash
kubectl -n web get radarrtrashprofiles,customformats.profile.radarr.kbridge.io,qualityprofiles.profile.radarr.kbridge.io
```

## Parameters

| Field | Default | Description |
|---|---|---|
| `providerConfig` | required | `ProviderConfig` of the Sonarr or Radarr instance. |
| `github` | required | `ProviderConfig` of GitHub. |
| `templateUrls` | none | Addresses of quality profiles of the guides. Only the file name counts : the file is read from the folder of the application at `ref`. |
| `qualityProfiles` | none | Values that replace those of the guides, for the profile of this `name`. `upgrade.min_format_score` is the score a release must add to replace a file. |
| `ref` | `master` | Branch, tag or commit of the guides. A commit freezes the profiles until you change it. |
| `deletionPolicy` | `Delete` | `Orphan` leaves in the application the profiles and formats that leave the selection, or whose instance is deleted. |

`templateUrls` and `qualityProfiles` have the names and the shape of the Configarr values, so a selection moves over as it is.

## What a profile receives

The graph follows the rules of Configarr :

- The formats that the profile lists, then those of every format group that is on by default and names the profile, keeping the formats the group marks as required or default.
- For each format, the score of the profile's score set, or the default score of the format when the set has none. A format whose score is zero is created but not scored.
- The allowed qualities, in the order of the guides, with their groups, and the cutoff.
- A format that two profiles use is created once per instance of the graph.

Each resource is named after the identifier of the guides, `cf-<trash_id>` or `qp-<trash_id>`, and carries it in the `trash-guides.info/trash-id` annotation. Three ConfigMaps named after the instance hold the intermediate results, which helps to see what the graph kept.

## Moving from Configarr

1. Stop Configarr for the profiles and formats that kbridge takes over. Two tools that write the same object undo each other.
2. Create the instance with the same `templateUrls` and `qualityProfiles`.
3. kbridge takes over the profiles and formats that already exist under the same name, through the [`kbridge.io/adopt`](operating.md#adopting-by-fields) annotation, and creates the others. A taken-over object is then updated to match the guides.

The formats that Configarr created and that no selected profile uses stay in the application : nothing manages them any more.

## Behaviour and limits

- A profile needs its formats to exist, so the graph creates the profiles once every format is ready. A hundred formats take about two minutes.
- Removing a profile from `templateUrls` deletes its `QualityProfile` and the formats that no other profile uses, in the application too, unless `deletionPolicy` is `Orphan`. A profile that a movie or a series still uses cannot be deleted : the application refuses.
- Use one instance of the graph per application instance. Two instances that select the same format for the same Radarr would both try to own it.
- Scores set by hand in the application are reverted at the next sync. Change a score by forking the guides and pointing a copy of the definition at the fork.
- The graph does not cover quality sizes, naming schemes, or the options of Configarr beyond `upgrade.min_format_score`, such as custom formats of your own or per-profile score changes. Write those as ordinary [`CustomFormat`](radarr.md) and `QualityProfile` resources.
- The graph handles up to 1000 formats, and its ConfigMaps hold the selected formats, well under their 1 MB limit for the whole guides.
