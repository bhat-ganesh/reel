# reel design

## Goal

Make working with **one release** on a **huge, shared cluster** feel instant.
k9s and Headlamp watch the whole namespace, so they slow down as it grows. reel
only ever asks for one release's objects, and it cuts every bit of overhead
out of each request.

**Non-goals:** a cluster-wide dashboard, a TUI, deploying things.

## Shape

One static Go binary built on cobra: `reel <release>` to see it, `reel <verb> [release] [part]` to do something with it.

```
main.go
internal/cli      commands, release resolution, completion
internal/kube     clients, token cache, server-side tables, exec, port-forward
internal/release  where releases come from: Helm records, or plain labels
internal/ui       colors, tables, inline fuzzy picker, confirms
internal/config   optional YAML config
```

How the pieces talk to each other and to the outside:

```mermaid
flowchart TB
    you(["you · terminal"]) --> cli

    subgraph reel["reel · one static Go binary"]
        cli["cli<br/>commands · release resolution · scope"]
        kube["kube<br/>client · token cache · server-side tables<br/>exec · port-forward · log streams"]
        release["release · sources<br/>Helm: records, roll / del via its SDK<br/>Labels: anything else"]
        ui["ui<br/>colors · tables · fuzzy picker"]
        config["config<br/>~/.config/reel/config.yaml"]
        cli --> kube
        cli --> release
        cli --> ui
        cli --> config
        release --> kube
    end

    kube -->|"HTTPS · protobuf / Tables"| api[("Kubernetes API server")]
    release -->|"roll / del"| api
    kube -.->|"exec credential,<br/>cached until it expires"| auth["aws eks get-token<br/>(or your kubeconfig's plugin)"]
    api --> kubelet["kubelet<br/>logs · exec · port-forward"]
```

Go over Rust: the tool spends nearly all its time waiting on the network, so
the language doesn't change the speed. Go has the official Helm SDK and the
same `client-go` that kubectl uses.

## Where the speed comes from

| Technique | Why it matters | Effect |
|---|---|---|
| **Read Helm release metadata only** | `helm list` downloads and decodes every release secret (base64 → gzip → JSON). The name, revision and status are already in the secret's labels. reel lists metadata only, with `status!=superseded` filtered on the server | 8.2s → 0.27s |
| **Parallel fan-out** | `rel` sends one request per resource type × label selector, all at once over a single HTTP/2 connection, while the manifest loads alongside. The client-side rate limit is raised to 100 requests/s (burst 200) rather than removed; revision decoding runs 8 at a time and `logs -a` follows at most 30 containers | 5.0s → ~0.35s |
| **Server-side tables** | Asks the API server for `as=Table`, the same columns kubectl prints, for built-in types and CRDs alike. reel doesn't ship any printers | less code, CRDs come free |
| **No API discovery** | Resource types are listed in the code as group/version/resource. A type the cluster doesn't have just returns 404 and is skipped | saves a round trip every run |
| **Token cache** | Exec credential plugins like `aws eks get-token` take about 300ms per run. reel caches the token (mode 0600, until it expires) and drops it on a 401 | saves ~300ms every run |
| **Protobuf** | Typed calls (pods, events, secrets) use protobuf, not JSON | faster decoding |
| **Cheap startup** | The picker is ~200 lines on `/dev/tty`. tcell-based finders cost ~15ms of init on *every* run. No git subprocess either: `.git/HEAD` is read directly | ~12ms init |

## Where releases come from

The commands don't know about Helm. They ask `internal/release`, which has two small interfaces:

- **`Source`** lists releases.
- **`Tracker`** is a source that also records revisions: current, get, rollback, delete. `hist`, `diff`, `yaml`, `vals`, `roll` and `del` need one, and say so when a release has none.

| | finds releases by | revisions |
|---|---|---|
| **Helm** (tracker) | the metadata of its storage secrets | yes |
| **Labels** (source) | the release label on Deployments, StatefulSets, DaemonSets and CronJobs | no |

Sources are asked in order and the first one that knows a release wins. Supporting another tool means one more implementation in `Sources()`.

- **Listing stays cheap.** All requests go out in parallel and ask for metadata only. The label ones are answered from the API server's cache and skip everything Helm manages on the server side, so next to nothing comes back. If there are no Helm records at all (another tool rendered the chart, or you can't read secrets), a second round drops that filter. In a namespace with ~390 releases, `ls` took 230 ms without them and 233 ms with them.
- **Helm reads** decode the storage secret `sh.helm.release.v1.<name>.v<rev>` directly. The output matches `helm get` byte for byte.
- **Helm writes** use `helm.sh/helm/v4/pkg/action`, so hooks, waits and revision bookkeeping behave exactly like `helm`, without needing it installed. Both always ask first: `del` makes you type the release name.
- **No guessing.** Kubernetes keeps rollout history per workload, not per release, and deleting by label can match too much. So without recorded revisions, reel doesn't offer `roll` or `del`.

## Finding a release's objects

What `reel my-app` does, in order. The label queries and the manifest load at the same time, so working out what the release owns costs no extra round trip:

```mermaid
flowchart TD
    cmd(["reel my-app"]) --> par(("in<br/>parallel"))
    par --> labels["label queries<br/>resource types × selectors<br/>server-side Tables, merged by UID"]
    par --> manifest["recorded revision<br/>manifest + hooks"]
    manifest --> unlabelled["manifest objects without labels<br/>fetched by name"]
    labels --> cand["candidate objects"]
    unlabelled --> cand
    manifest --> owners["what the release owns<br/>manifest objects + owner chains<br/>pod → ReplicaSet → Deployment<br/>pod → Job → CronJob · PVC → StatefulSet"]
    cand --> check{"owned by<br/>the release?"}
    owners --> check
    check -->|"no: a leftover"| left["dropped<br/>(shown with -e)"]
    check -->|yes| part{"[part] given?"}
    part -->|no| show["show the whole release<br/>finished runs hidden"]
    part -->|yes| narrow["narrow to the part<br/>name suffix · exact name · component label"]
    narrow --> show
```

The same steps in words:

1. **Label queries:** every configured selector (`app.kubernetes.io/instance=`, `release=`, …), for every resource type, all in parallel, merged by UID.
2. **The manifest,** fetched at the same time. For Helm, one `LIST` of `owner=helm,status!=superseded,name=<rel>` returns the deployed revision and any newer failed or pending one, so the status line needs no extra request. Hook manifests and `*List` items count too.
3. **Root resolution.** Every object maps to the manifest object it belongs to: itself, or its controller.
   - Pod → ReplicaSet `<deploy>-<pod-template-hash>` → Deployment
   - Pod → Job `<cronjob>-<digits>` → CronJob
   - Pod / Job / ReplicaSet → a manifest owner
   - PVC named `<claimTemplate>-<sts>-<n>` → StatefulSet

   Objects that map to nothing are leftovers.
4. **Unlabelled manifest objects** (e.g. CronJobs inside a `CronJobList`) are fetched by `metadata.name`, in parallel.
5. **Pick what to show.** Default: every object with a root, i.e. the whole release. `[part]` narrows to root `<release>-<part>`, root `<part>`, or a component label (`component` or `app.kubernetes.io/component`) equal to `<part>`. Finished runs (Succeeded pods, complete Jobs) are hidden unless you pass `--finished`. Old ReplicaSets scaled to 0 are hidden unless you pass `-o`.

`-e/--everything` adds finished runs and labelled leftovers. With no record of the release, its labels alone decide and steps 2 to 4 are skipped.

Release argument: a name, `.` (the current git branch slug, trimmed down to
the longest prefix that matches a release, since names are often truncated),
or nothing (picker). The picker skips itself when there's only one choice. With
no terminal it fails and lists the options, so scripts work.

## Target cluster

`-C/--context` and `-n` on any command > `REEL_CONTEXT`/`REEL_NAMESPACE` > config >
kubeconfig's current context and namespace, however they were set.

## Trade-offs / later

- `logs -a` streams the pods that exist when it starts. It doesn't pick up new pods the way stern does.
- `pods -w` re-polls every 2s instead of using a watch. It's simpler and cheap.
- `vals -a` merges chart defaults with plain YAML deep-merge semantics, close
  to Helm's coalescing but not identical.
