<div align="center">

# 🎣 reel

**Reel in a Helm release. Everything it owns, in one fast command.**

[![ci](https://github.com/bhat-ganesh/reel/actions/workflows/ci.yml/badge.svg)](https://github.com/bhat-ganesh/reel/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/bhat-ganesh/reel?sort=semver)](https://github.com/bhat-ganesh/reel/releases)
[![license](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

</div>

You're on a shared cluster. The namespace has **500 Helm releases** in it. You open k9s and go make coffee ☕. You come back and it's still loading. Headlamp is thinking about it too. 🐌

`reel` doesn't care about the other 499 releases. You give it **one release** and it fetches exactly that release's stuff: resources, pods, logs, a shell, values, history, rollback. It does that as fast as the API server can answer.

```console
$ reel res my-app            # everything my-app owns, in ~0.3s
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

`[component]` narrows things down to pods with that component label, e.g. `web` or `worker`.

### 🎯 Exact by default

reel shows what the release **actually owns**: the objects in its Helm manifest (and hooks), plus what those create (ReplicaSets, Pods, cronjob Jobs, StatefulSet PVCs).

Label selectors alone over-match. Leftovers from old revisions and other releases that reuse the same label values look identical. Want those too? Add **`-e` / `--everything`**, which adds anything carrying the release's labels on top.

```console
$ reel res my-app        # exactly what the release owns
$ reel res -e my-app     # …plus labelled leftovers 🧹
```

### 🗺️ Which cluster / namespace?

On any command, use `-C <context>` and `-n <namespace>`:
```console
$ reel res -C prod-cluster -n payments api
```
Without flags, reel uses **whatever kubectx / kubens are set to**. Precedence: flags → `REEL_CONTEXT`/`REEL_NAMESPACE` → config → kubeconfig. Every `res`/`pods` run prints a little `📍 context › namespace › release` line so you always know where you are.

### 🐳 Kubernetes
| command | what it does |
|---|---|
| `reel res [rel]` | everything the release owns: pods, svc, deploys, jobs, ingresses, HTTPRoutes, secrets… (`-o` for wide) |
| `reel pods [rel] [comp]` | its pods, wide. `-w` refreshes them live 👀 |
| `reel logs [rel] [comp]` | pick a pod and follow it. `-a` streams **all** pods with colored prefixes, `-p` shows the previous crash 💥, plus `--since 10m` and `--tail N` |
| `reel exec [rel] [comp] [-- cmd]` | open a shell (bash if it's there), or run a command |
| `reel desc [rel] [comp]` | a pod's containers, states, last termination, resources and events |
| `reel ev [rel]` | recent events for the release's objects (`-W` for warnings only) |
| `reel pf [rel] [port]` | port-forward to one of its services 🔌 (`-l` sets the local port) |
| `reel restart [rel]` | rollout-restart the deployments/statefulsets you pick (TAB marks several) 🔄 |

### ⛵ Helm
| command | what it does |
|---|---|
| `reel ls [filter]` | releases, newest first (`-A` for all namespaces) |
| `reel status [rel]` | status, chart, notes |
| `reel hist [rel]` | revision history |
| `reel vals [rel]` | the values it was deployed with (`-a` adds chart defaults, `-r N` picks a revision) |
| `reel man [rel]` | the rendered manifest (`-r N`) |
| `reel roll [rel] [rev]` | roll back. No revision → you pick one. Always asks first ⏪ |
| `reel del [rel]` | uninstall. You have to **type the release name** to confirm 🧨 |

Rollback and uninstall run through the official Helm SDK, so hooks, waits and new revisions behave exactly like `helm` does.

## 🛠️ Config (optional)

`~/.config/reel/config.yaml` (or `$REEL_CONFIG`). You can skip it entirely. Here's the handy stuff:

```yaml
# context: my-review-cluster   # only if you want to pin one instead of following kubectx

componentLabel: component      # what [component] matches on

resources:                     # extra CRDs for `reel res`
  - gateway.envoyproxy.io/v1alpha1/backendtrafficpolicies

commands:                      # → `reel rails my-app`  🚂
  rails:
    description: Rails console in a web pod
    component: web
    command: [bin/rails, console]
```

Every option is in [`examples/config.yaml`](examples/config.yaml).

## 🤔 FAQ

**Is this a k9s replacement?** For "I care about one release", yes. For "show me the whole cluster", no. That's exactly the job reel skips on purpose 🙃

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
