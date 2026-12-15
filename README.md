<div align="center">

# 🎣 reel

**Reel in a Helm release. Everything it owns, in one fast command.**

[![ci](https://github.com/bhat-ganesh/reel/actions/workflows/ci.yml/badge.svg)](https://github.com/bhat-ganesh/reel/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/bhat-ganesh/reel?sort=semver)](https://github.com/bhat-ganesh/reel/releases)
[![license](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

<br>

![reel in action: helm list vs reel ls, the scaling chart, rel, and colorful logs](docs/demo.gif)

<sub>🎬 22-second teaser · [download the full 70-second film, with music](https://github.com/bhat-ganesh/reel/raw/main/docs/reel-demo.mp4) (MP4, 5 MB) · everything runs on a throwaway local cluster with invented releases</sub>

</div>

You're on a shared cluster. The namespace has **500 Helm releases** in it.

You type `helm list` and wait... and wait... 5 seconds later it's done, after decoding every release in the namespace and eating 1.3 GB of RAM. 🫠 You just want one app's pods, so you try `kubectl get all -l app.kubernetes.io/instance=my-app`. Half the release is missing, because the sub-charts use a different label. So you run it again with `release=my-app`. Then once more for the CronJobs, which have no labels at all. 🤦

So you give up and open k9s, and go make coffee ☕. You come back and it's still loading. Headlamp is thinking about it too. 🐌

`reel` doesn't care about the other 499 releases. You give it **one release** and it fetches exactly that release's stuff: resources, pods, logs, a shell, values, history, rollback. It does that as fast as the API server can answer.

```console
$ reel rel my-app            # my-app's pods, svc, deploy, routes… in ~0.3s
$ reel logs my-app web -a    # tail every web pod at once
$ reel rails my-app          # your own shortcuts, from config 🚂
$ reel roll my-app           # pick a revision, confirm, rolled back ⏪
```

## ⚡ How fast?

Benchmarked with [hyperfine](https://github.com/sharkdp/hyperfine) on a real shared namespace (**481 releases**, EKS, from a laptop):

| task | 🎣 reel | the usual way | |
|---|---:|---|---:|
| list releases | **241 ms** | `helm list`: 4963 ms | **21× faster** 🚀 |
| everything in one release | **454 ms** | `helm get manifest \| kubectl get -f -`: 5167 ms | **11×** |
| | | `kubectl get all,… -l …`: 2145 ms | **4.7×** |
| pods of a release | **242 ms** | `kubectl get pods -l …`: 988 ms | **4×** |
| release status | **305 ms** | `helm status`: 5447 ms | **18×** |
| history / values / manifest | **~300 ms** | `helm history` / `get values` / `get manifest`: 740–1010 ms | **2.5–3×** |
| startup | **17 ms** | kubectl 25 ms · helm 29 ms | 🏎️ |
| k9s / Headlamp on this namespace | | tens of seconds 🐌☕ | |

Full tables, memory use and a script to reproduce on your own cluster: **[BENCHMARKS.md](BENCHMARKS.md)**.

📈 **The bigger the cluster, the bigger the gap.** `helm list` reads every release, so it slows down (and eats RAM) as the namespace grows. reel only reads the labels, so it barely notices: on a local test cluster, **0.8 s → 4.6 s** for helm and **0.04 s → 0.06 s** for reel going from 160 to 986 releases. [Details](BENCHMARKS.md#-the-bigger-the-cluster-the-bigger-the-gap).

How it's done is in [DESIGN.md](DESIGN.md). Short version: it skips work 🦥 (only reads metadata, does no API discovery, reuses cached auth tokens) and runs every request in parallel 🐙.

## 📦 Install

```sh
brew install bhat-ganesh/tap/reel        # 🍺 macOS & Linux
# or
go install github.com/bhat-ganesh/reel@latest
```

**Prereqs:** a kubeconfig. If your clusters authenticate through an exec plugin (e.g. EKS → `aws` CLI), you need that plugin too. That's the whole list. You don't need `kubectl`, `helm`, `fzf`, `stern` or `k9s` 🎉

Shell completion (release names included) comes with the brew install. Otherwise:
```sh
source <(reel completion zsh)    # or bash / fish
```

## 🕹️ Commands

`<release>` is optional everywhere:
- **a name:** `reel pods my-app`
- **nothing:** opens a fuzzy picker 🔍
- **`.`:** fuzzy-matches your **current git branch**. Handy for review apps: `cd my-repo && reel logs .`

`[part]` picks a part of an umbrella release: `reel logs my-app worker` → `my-app-worker`. It also works with the part's full name or its component label (`web`).

### 🎯 What counts as "the release"

**Everything the release owns**: web, workers, sidecar charts, its databases, its cronjobs. It's what `helm` deployed, worked out from the release's own **Helm manifest** plus owner references (pod → ReplicaSet → Deployment, Job → CronJob, PVC → StatefulSet).

```console
$ reel pods my-app            # all of my-app's pods
$ reel logs my-app worker     # just the my-app-worker part (or a component label)
$ reel pods my-app --finished # include Completed cronjob runs
$ reel rel -e my-app          # everything, incl. leftovers from old revisions 🧹
```

- **Finished cronjob/job runs** (Completed pods, complete Jobs) are hidden by default, with a one-line count. Failed ones stay visible.
- **Leftovers** that still carry the release's labels but aren't in its manifest any more are left out. Labels alone over-match; `-e` brings them back.
- **Not a Helm release?** reel falls back to the label selectors and tells you.

### 🗺️ Which cluster / namespace?

On any command, use `-C <context>` and `-n <namespace>`:
```console
$ reel rel -C prod-cluster -n payments api
```
Without flags, reel uses your **kubeconfig's current context and namespace**, however you set them. Precedence: flags → `REEL_CONTEXT`/`REEL_NAMESPACE` → config → kubeconfig. Every `rel`/`pods` run prints a little `📍 context › namespace › release` line so you always know where you are.

Output is colorized 🌈 when you're in a terminal: statuses, READY counts, restarts, ages, in **logs**: levels, timestamps and JSON keys, and in `vals` / `man`: YAML keys, strings and numbers. The text itself is never touched. Piped output is plain by default; `--color=always` keeps color through a pipe, and `NO_COLOR=1` (or `--color=never`) turns it off. Lists are sorted by name, so a release's parts group together. `ls` is newest first, and `hist`/`ev` are chronological. Every command starts with a `📍 context › namespace › release` line on stderr.

Every command has a short alias, shown after the `·` and in `reel help`: `reel r`, `reel p`, `reel l`, `reel d`… Ctrl-C at any prompt aborts, and a second Ctrl-C force-quits.

### 🐳 Kubernetes
| command | what it does |
|---|---|
| `reel rel [rel] [part]` · `r` | the release's resources: pods, svc, deploys, jobs, ingresses, HTTPRoutes, secrets… plus any custom resources the release's manifest contains (`-o` adds wide columns + idle ReplicaSets) |
| `reel pods [rel] [part]` · `p` | its pods (kubectl columns; `-o` adds IP, NODE…). `-w` refreshes them live in place, flagging pods that change ✦ 👀 |
| `reel logs [rel] [part]` · `l` | pick a pod and follow it. `-a` streams **all** pods with colored prefixes, `-p` shows the previous crash 💥, plus `--since 10m` and `--tail N` |
| `reel exec [rel] [part] [-- cmd]` · `x` | open a shell (bash if it's there), or run a command. `-T` skips the terminal for commands that just print (more reliable for big output) |
| `reel desc [rel] [part]` · `d` | a compact pod summary: containers, states, last crash, resources, events. `-e` gives the full `kubectl describe`. With no arguments it lets you pick any resource type, then an object (kubectl describe for core types, spec + status + events for CRDs). `-x` shows the release's Secrets with decoded values 🔓 |
| `reel ev [rel]` · `e` | recent events for the release's objects (`-W` for warnings only) |
| `reel pf [rel] [port]` · `f` | port-forward to one of its services 🔌 (`-l` sets the local port) |
| `reel restart [rel] [part]` · `rs` | rollout-restart the deployments/statefulsets you pick (TAB marks several) 🔄 |
| `reel kill [rel] [part]` · `k` | delete the pods you pick (TAB marks several) and let their controller recreate them 💀 (`--force` = no grace period) |

### ⛵ Helm
| command | what it does |
|---|---|
| `reel ls [filter]` · `list` | releases, newest first (`-A` for all namespaces) |
| `reel status [rel]` · `s` | status, chart, revision (`--notes` for release notes) |
| `reel hist [rel]` · `h` | revision history |
| `reel vals [rel]` · `v` | the values it was deployed with (`-a` adds chart defaults, `-r N` picks a revision) |
| `reel man [rel]` · `m` | the rendered manifest (`-r N`) |
| `reel diff [rel] [revA] [revB]` · `df` | what changed between two revisions, using the REV numbers from `hist` (default: previous vs latest; values, or `-m` for the manifest) 🔀 |
| `reel roll [rel] [rev]` · `rb` | roll back. No revision → you pick one. Always asks first ⏪ |
| `reel del [rel]` | uninstall. You have to **type the release name** to confirm 🧨 |

Rollback and uninstall run through the official Helm SDK, so hooks, waits and new revisions behave exactly like `helm` does.

## 🛠️ Config (optional)

`~/.config/reel/config.yaml` (or `$REEL_CONFIG`). You can skip it entirely. Here's the handy stuff:

```yaml
# context: my-review-cluster   # only to pin one instead of using kubeconfig's current

componentLabel: tier           # extra label key [part] matches (it already checks `component` and `app.kubernetes.io/component`)

resources:                     # extra types for `reel rel` (CRDs in the release manifest are found automatically)
  - gateway.envoyproxy.io/v1alpha1/backendtrafficpolicies

commands:                      # → `reel rails my-app`  🚂
  rails:
    description: Rails console in a web pod
    component: web
    command: [bin/rails, console]
```

Every option is in [`examples/config.yaml`](examples/config.yaml).

> 💡 A shortcut that only prints something (like `printenv`) should say `tty: false`. A terminal-less exec is more reliable for large or fast output; shells and consoles keep the default.

## 🤔 FAQ

**Is this a k9s replacement?** For "I care about one release", yes. For "show me the whole cluster", no. That's exactly the job reel skips on purpose 🙃

**How do I search the logs?** Pipe to grep: `reel logs my-app -a | grep -i error` (log levels are usually uppercase, hence `-i`). Piped output is plain; if you want color through a pipe, add `--color=always` (`reel logs my-app -a --color=always | grep --color=always -i error | less -R`).

**Is it gentle on the cluster?** Yes. reel only reads (plus the changes you confirm), a `rel` is about 40 small requests, and it caps itself at 100 requests/s, 8 revisions at a time for `hist`/`roll`, and 30 followed containers for `logs -a`.

**Where's the auth token cache?** In `~/.cache/reel/tokens`, with mode 0600 and kept only until the token expires. It saves ~300ms of `aws eks get-token` on every run. Turn it off with `REEL_NO_TOKEN_CACHE=1`.

**My chart uses different labels.** Set `selectors:` in the config. Every selector is queried and the results are merged. Objects the manifest owns but that carry no labels at all are fetched by name, so they show up anyway.

**Why is it called reel?** 🎣 You reel in one release instead of trawling the whole ocean. Also: re(lease) + el. Also: it sounded cool.

## 🧑‍💻 Hacking

```sh
go test ./...
go build -o reel . && ./reel --help
```
Tag `vX.Y.Z` → GitHub Actions + GoReleaser build the binaries and update the Homebrew tap.

---

<div align="center">Made with ☕ and impatience. Apache-2.0.</div>
