<div align="center">

# 🎣 reel

**Everything about one app on Kubernetes, in one command.**

[![ci](https://github.com/bhat-ganesh/reel/actions/workflows/ci.yml/badge.svg)](https://github.com/bhat-ganesh/reel/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/bhat-ganesh/reel?sort=semver)](https://github.com/bhat-ganesh/reel/releases)
[![license](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

</div>

https://github.com/user-attachments/assets/5d8e1d9c-6302-44a4-b69e-82f8fc12d092

<div align="center">

<sub>🎬 70 seconds, with music · everything runs on a throwaway local cluster with invented releases</sub>

</div>

Your app is a few dozen objects in a cluster full of thousands. `kubectl` needs you to know what to ask for, label by label. k9s shows you *everyone's* stuff, once it's done loading ☕.

`reel` shows you **just yours**: name an app (reel calls it a *release*) and you get its pods, services, routes, secrets and custom resources, plus everything you'd want to do with them.

## ✨ What you get

### 👀 The whole picture

```console
$ reel my-app
📍 my-cluster › production › my-app
✅ deployed · rev 12 · my-app-1.4.0 · 2h ago

POD                            READY   STATUS    RESTARTS   AGE
my-app-7c779f7dd6-7cvhx        2/2     Running   0          2h
my-app-worker-5857f7c9b9-n4brl 1/1     Running   0          2h
…then services, deployments, jobs, routes, secrets, custom resources
```

Nobody else's pods, and no leftovers from last month's deploy. If the last deploy failed, you see why, and what's still running.

### 🔍 Never type a full name again

Leave the name out and a fuzzy picker opens. It's built in, and it's there whenever there's something to choose: releases, pods, containers, revisions.

```console
$ reel logs          # start typing: "pza" finds pizza-api
$ reel logs .        # or a dot: the app for your current git branch
```

### 🔧 Then do something about it

```console
$ reel logs my-app -a      # every pod in one colorful stream
$ reel desc my-app         # pick a type, pick an object, see it all
$ reel exec my-app worker  # a shell in the worker
$ reel diff my-app         # what changed in the last deploy?
$ reel roll my-app         # …undo that ⏪
```

### 🚂 Make it yours

Every team has its own console, scripts and custom resources. Put them in one small file and they become part of reel:

```yaml
# ~/.config/reel/config.yaml
commands:
  rails:                                      # → reel rails my-app
    description: Rails console in a web pod
    component: web
    command: [bin/rails, console]
  psql:                                       # → reel psql my-app
    description: SQL shell
    component: postgresql
    command: [psql, -U, postgres]

resources:                                    # → listed in `reel my-app`, next to its pods
  - argoproj.io/v1alpha1/rollouts
  - gateway.envoyproxy.io/v1alpha1/backendtrafficpolicies
```

- **Commands** find a running pod for you, run in its main container, and take extra arguments: `reel psql my-app -- -c 'select 1'`. They show up in `reel help` like any other.
- **Custom resources** get the same treatment as built-in ones: they're listed with the columns their authors chose, and `reel desc` shows their spec, status and events. The ones in your app's own manifest are found **without any config**. List the types an operator creates for your app, and reel shows those that carry your app's label and belong to something in it.

### ⚡ And it's quick, on any size of cluster

On a real shared namespace with **481 releases** (EKS, from a laptop):

| task | 🎣 reel | the usual way | |
|---|---:|---|---:|
| everything in one release | **0.45 s** | `kubectl get all,… -l …`: 2.1 s | **4.7×** |
| pods of a release | **0.24 s** | `kubectl get pods -l …`: 1.0 s | **4×** |
| list releases | **0.24 s** | `helm list`: 5.0 s and 1.3 GB of RAM 🫠 | **21×** 🚀 |

It only ever asks about your one app, so it barely slows down as the cluster grows: going from 160 to 986 releases, `helm list` went from 0.8 s to 4.6 s and `reel ls` from 0.04 s to 0.06 s. It's gentle on the API server too: no watches, nothing running in the background, and a cap on requests.

[All the benchmarks](BENCHMARKS.md), with a script to run them yourself · [How it works](DESIGN.md)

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

**`reel my-app`** shows the release: its state and everything in it. Every other command works on a release the same way:

| look 👀 | |
|---|---|
| `reel [rel] [part]` | the release's state, then its pods, svc, deploys, jobs, routes, secrets and custom resources (`-o` adds wide columns + idle ReplicaSets). `reel rel` · `r` is the long form, with a picker |
| `reel ls [filter]` | releases, newest first (`-A` for all namespaces) |
| `reel pods [rel] [part]` · `p` | its pods (`-o` adds CPU, MEM, IP, NODE…). `-w` refreshes them live, flagging pods that change ✦ |
| `reel logs [rel] [part]` · `l` | pick a pod and follow it. `-a` streams **all** pods with colored prefixes, `-p` shows the previous crash 💥, plus `--since 10m` and `--tail N` |
| `reel desc [rel] [part]` · `d` | describe anything in it: pick a type, then an object (pods get a compact summary, `-e` for the full `kubectl describe`). `-x` decodes Secret values 🔓 |
| `reel ev [rel] [part]` · `e` | recent events for its objects (`-W` for warnings only) |

| act 🔧 | |
|---|---|
| `reel exec [rel] [part] [-- cmd]` · `x` | open a shell, or run a command (`-T` skips the terminal: more reliable for big output) |
| `reel pf [rel] [port]` · `f` | port-forward to one of its services 🔌 (`-l` sets the local port) |
| `reel restart [rel] [part]` · `rs` | rollout-restart the deployments/statefulsets you pick 🔄 |
| `reel kill [rel] [part]` · `k` | delete the pods you pick; their controller recreates them 💀 (`--force` = no grace period) |
| `reel roll [rel] [rev]` · `rb` | roll back. No revision → you pick one. Always asks first ⏪ |
| `reel del [rel]` | delete the whole release. You have to **type its name** to confirm 🧨 |

| what changed 🔀 | |
|---|---|
| `reel hist [rel]` · `h` | revision history |
| `reel diff [rel] [revA] [revB]` · `df` | what changed between two revisions (default: previous vs latest; values, or `-y` for the YAML) |
| `reel yaml [rel]` · `y` | the Kubernetes YAML it was deployed as (`-r N` picks a revision) |
| `reel vals [rel]` · `v` | the values it was deployed with (`-a` adds the defaults, `-r N`) |

Plus [your own commands](#-make-it-yours) 🚂

**`[rel]`** is a name, `.` to fuzzy-match your **current git branch** (handy for review apps: `cd my-repo && reel logs .`), or nothing for a fuzzy picker 🔍

**`[part]`** narrows to one part: `reel logs my-app worker` → `my-app-worker`. The part's full name or its component label (`web`) work too.

### 🎯 What counts as "the release"

**Everything it owns**: web, workers, sidecars, its databases, its cronjobs. reel doesn't care which tool deployed it:

| deployed with | reel goes by | you get |
|---|---|---|
| **Helm** | the recorded manifest, plus owner references (pod → ReplicaSet → Deployment…) | everything |
| **anything else** | the standard `app.kubernetes.io/instance` label (or [your own](#️-config-optional)) | every resource with that label, but not `hist`, `diff`, `yaml`, `vals`, `roll` and `del`, which need recorded revisions |

Need another tool's history and rollback? It's [one interface to implement](DESIGN.md#where-releases-come-from).

```console
$ reel pods my-app            # all of my-app's pods
$ reel logs my-app worker     # just the my-app-worker part (or a component label)
$ reel pods my-app --finished # include Completed cronjob runs
$ reel my-app -e              # everything, incl. leftovers from old revisions 🧹
```

- **Finished cronjob/job runs** (Completed pods, complete Jobs) are hidden by default, with a one-line count. Failed ones stay visible.
- **Leftovers** that still carry the release's labels but aren't in its manifest any more are left out. Labels alone over-match; `-e` brings them back.

### 🗺️ Which cluster / namespace?

On any command, use `-C <context>` and `-n <namespace>`:
```console
$ reel api -C prod-cluster -n payments
```
Without flags, reel uses your **kubeconfig's current context and namespace**, however you set them. Precedence: flags → `REEL_CONTEXT`/`REEL_NAMESPACE` → config → kubeconfig. Every command prints a `📍 context › namespace › release` line (on stderr) so you always know where you are.

Output is colorized 🌈 in a terminal (tables, logs, YAML), and the text itself is never touched. Piped output is plain; `--color=always` keeps color through a pipe, `NO_COLOR=1` or `--color=never` turns it off.

Ctrl-C at any prompt aborts. `roll` and `del` go through the tool that deployed the release (for Helm, its official SDK), so hooks, waits and new revisions behave exactly as you'd expect.

## 🛠️ Config (optional)

`~/.config/reel/config.yaml` (or `$REEL_CONFIG`). Beyond [`commands` and `resources`](#-make-it-yours):

```yaml
context: my-review-cluster     # pin a cluster instead of using kubeconfig's current one
namespace: review

selectors:                     # which labels hold the release name (these two are the default)
  - app.kubernetes.io/instance={release}
  - release={release}

componentLabel: tier           # extra label key [part] matches, besides `component`
```

Every option, explained: [`examples/config.yaml`](examples/config.yaml).

> 💡 A command that only prints something (like `printenv`) should say `tty: false`. It's more reliable for large or fast output; shells and consoles keep the default.

## 🤔 FAQ

**Is this a k9s replacement?** For "I care about one release", yes. For "show me the whole cluster", no. That's exactly the job reel skips on purpose 🙃

**How do I search the logs?** Pipe to grep: `reel logs my-app -a | grep -i error`. Add `--color=always` (and `grep --color=always`) if you want color through the pipe.

**Does reel show my secrets?** Only when you ask: `reel desc -x` decodes the Secret you pick. Without `-x` you see key names and sizes.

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
