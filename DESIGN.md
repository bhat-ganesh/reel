# reel design

## Goal

Make working with **one Helm release** on a **huge, shared cluster** feel instant.
k9s and Headlamp watch the whole namespace, so they slow down as it grows. reel
only ever asks for one release's objects, and it cuts every bit of overhead
out of each request.

**Non-goals:** a cluster-wide dashboard, a TUI, installing or upgrading charts.

## Shape

One static Go binary built on cobra: `reel <verb> [release] [part]`.

```
main.go
internal/cli      commands, release resolution, completion
internal/kube     clients, token cache, server-side tables, exec, port-forward
internal/release  Helm storage reader (reads) + Helm SDK (rollback/uninstall)
internal/ui       colors, tables, inline fuzzy picker, confirms
internal/config   optional YAML config
```

Go over Rust: the tool spends nearly all its time waiting on the network, so
the language doesn't change the speed. Go has the official Helm SDK and the
same `client-go` that kubectl uses.

## Where the speed comes from

| Technique | Why it matters | Effect |
|---|---|---|
| **Read Helm release metadata only** | `helm list` downloads and decodes every release secret (base64 → gzip → JSON). The name, revision and status are already in the secret's labels. reel lists metadata only, with `status!=superseded` filtered on the server | 8.2s → 0.27s |
| **Parallel fan-out** | `res` sends one request per resource type × label selector, all at once over a single HTTP/2 connection, while the manifest loads alongside. The client-side rate limit is raised to 100 requests/s (burst 200) rather than removed; revision decoding runs 8 at a time and `logs -a` follows at most 30 containers | 5.0s → ~0.35s |
| **Server-side tables** | Asks the API server for `as=Table`, the same columns kubectl prints, for built-in types and CRDs alike. reel doesn't ship any printers | less code, CRDs come free |
| **No API discovery** | Resource types are listed in the code as group/version/resource. A type the cluster doesn't have just returns 404 and is skipped | saves a round trip every run |
| **Token cache** | Exec credential plugins like `aws eks get-token` take about 300ms per run. reel caches the token (mode 0600, until it expires) and drops it on a 401 | saves ~300ms every run |
| **Protobuf** | Typed calls (pods, events, secrets) use protobuf, not JSON | faster decoding |
| **Cheap startup** | The picker is ~200 lines on `/dev/tty`. tcell-based finders cost ~15ms of init on *every* run. No git subprocess either: `.git/HEAD` is read directly | ~12ms init |

## Helm: reads vs writes

- **Reads** (`ls`, `status`, `hist`, `vals`, `man`) decode the storage secrets
  `sh.helm.release.v1.<name>.v<rev>` directly. The output matches `helm get`
  byte for byte, which was checked by diffing.
- **Writes** (`roll`, `del`) use `helm.sh/helm/v4/pkg/action`, so hooks, waits and
  revision bookkeeping behave exactly like `helm`. That's worth ~7ms of startup
  and a bigger binary, and nothing needs `helm` installed. Both always ask
  first: `del` makes you type the release name.

## Finding a release's objects

1. **Label queries:** every configured selector (`app.kubernetes.io/instance=`, `release=`, …), for every resource type, all in parallel, merged by UID.
2. **The manifest,** fetched at the same time. One `LIST` of `owner=helm,status=deployed,name=<rel>` returns the deployed revision, so no extra round trip is needed. Hook manifests and `*List` items count too.
3. **Root resolution.** Every object maps to the manifest object it belongs to: itself, or its controller.
   - Pod → ReplicaSet `<deploy>-<pod-template-hash>` → Deployment
   - Pod → Job `<cronjob>-<digits>` → CronJob
   - Pod / Job / ReplicaSet → a manifest owner
   - PVC named `<claimTemplate>-<sts>-<n>` → StatefulSet

   Objects that map to nothing are leftovers.
4. **Unlabelled manifest objects** (e.g. CronJobs inside a `CronJobList`) are fetched by `metadata.name`, in parallel.
5. **Pick what to show.** Default: every object with a root, i.e. the whole release. `[part]` narrows to root `<release>-<part>`, root `<part>`, or a component label (`component` or `app.kubernetes.io/component`) equal to `<part>`. Finished runs (Succeeded pods, complete Jobs) are hidden unless you pass `--finished`. Old ReplicaSets scaled to 0 are hidden unless you pass `-o`.

`-e/--everything` adds finished runs and labelled leftovers. If the name isn't a Helm release, reel falls back to labels and says so.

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
