# ⚡ Benchmarks

reel vs. the tools you'd otherwise reach for, on a real shared namespace. Every command does the same job over the same network, from a laptop, against EKS.

**Reproduce on your cluster:**

```sh
brew install hyperfine
CONTEXT=my-ctx NAMESPACE=my-ns RELEASE=my-release ./scripts/bench.sh > bench.md
```

## Results (reel v0.1.2, Dec 2026)

Cluster namespace with **481 releases**, release `<release>`, 5 runs each (after 1 warmup), via [hyperfine](https://github.com/sharkdp/hyperfine). Since then `reel status` became the first line of `reel <release>`, and `reel man` became `reel yaml`.

#### List releases

| command | mean | ± | peak RAM | vs reel |
|---|---:|---:|---:|---:|
| `reel ls` | 241 ms | 10 | 45 MB | 1× |
| `helm list --max 0` | 4963 ms | 1097 | 1315 MB | 20.6× |

#### Everything in one release

| command | mean | ± | peak RAM | vs reel |
|---|---:|---:|---:|---:|
| `reel rel <release>` | 454 ms | 97 | 52 MB | 1× |
| `env REEL_NO_TOKEN_CACHE=1 reel rel <release>` | 1108 ms | 427 | 72 MB | 2.4× |
| `kubectl get all,ingress,configmap,secret,pvc,serviceaccount,pdb,hpa -l app.kubernetes.io/instance=<release>` | 2145 ms | 370 | 72 MB | 4.7× |
| `helm get manifest <release> \| kubectl get -f -` | 5167 ms | 451 | 72 MB | 11.4× |

#### Pods of a release

| command | mean | ± | peak RAM | vs reel |
|---|---:|---:|---:|---:|
| `reel pods <release>` | 242 ms | 15 | 48 MB | 1× |
| `kubectl get pods -o wide -l app.kubernetes.io/instance=<release>` | 988 ms | 384 | 72 MB | 4.1× |

#### Release status

| command | mean | ± | peak RAM | vs reel |
|---|---:|---:|---:|---:|
| `reel status <release>` | 305 ms | 19 | 45 MB | 1× |
| `helm status <release>` | 5447 ms | 536 | 72 MB | 17.8× |

#### Revision history

| command | mean | ± | peak RAM | vs reel |
|---|---:|---:|---:|---:|
| `reel hist <release>` | 317 ms | 21 | 45 MB | 1× |
| `helm history <release>` | 1008 ms | 433 | 72 MB | 3.2× |

#### Values

| command | mean | ± | peak RAM | vs reel |
|---|---:|---:|---:|---:|
| `reel vals <release>` | 305 ms | 21 | 49 MB | 1× |
| `helm get values <release>` | 967 ms | 496 | 72 MB | 3.2× |

#### Rendered manifest

| command | mean | ± | peak RAM | vs reel |
|---|---:|---:|---:|---:|
| `reel man <release>` | 294 ms | 22 | 45 MB | 1× |
| `helm get manifest <release>` | 738 ms | 34 | 72 MB | 2.5× |

#### Startup (no cluster call)

| command | mean | ± | peak RAM | vs reel |
|---|---:|---:|---:|---:|
| `reel --version` | 17 ms | 2 | 37 MB | 1× |
| `kubectl version --client` | 25 ms | 0 | 42 MB | 1.4× |
| `helm version` | 29 ms | 1 | 45 MB | 1.7× |

## Reading the numbers 🔍

- **`helm list` / `helm status` are slow** because Helm downloads and decodes release payloads. `helm list` decodes *every* release (that's the 1.3 GB). reel reads only the labels Helm already writes on its storage secrets.
- **The `kubectl get … -l` row does less work than reel.** It uses one label selector and skips the manifest check, and reel is still ~5× faster. `helm get manifest | kubectl get -f -` is the closest kubectl/helm equivalent of reel's exact matching.
- **The token cache matters.** Each `kubectl`/`helm` run calls `aws eks get-token` (~300–600 ms), and reel reuses a cached token. With the cache off (`REEL_NO_TOKEN_CACHE=1`), reel is still ~2× faster than kubectl, thanks to parallel requests and no API discovery.
- **Peak RAM** includes the auth plugin child process (`aws` is ~70 MB of Python), which is why so many rows show the same number.
- **k9s / Headlamp** aren't in the table because they're interactive. On this namespace they take tens of seconds to become usable, since they list and watch the whole namespace.

## 📈 The bigger the cluster, the bigger the gap

`helm list` downloads and decodes every release in the namespace; reel lists only the labels Helm already
writes on its storage secrets. So helm's time and memory grow with the namespace, and reel's barely move.

Measured on a throwaway local [kind](https://kind.sigs.k8s.io/) cluster (same laptop, same method for both tools:
[hyperfine](https://github.com/sharkdp/hyperfine), 1 warm-up + 10 runs, `helm list --max 0` vs `reel ls`, output to a pipe).
Every release is a tiny chart that carries ~100 KB of files (releases store their whole chart, so real ones are no lighter).

| releases in the namespace | `helm list --max 0` | helm peak RAM | `reel ls` | reel peak RAM |
|---:|---:|---:|---:|---:|
| 160 | 0.79 s ± 0.28 | 124 MB | 0.037 s ± 0.002 | 41 MB |
| 518 | 2.91 s ± 1.21 | 295 MB | 0.037 s ± 0.002 | 42 MB |
| 986 | 4.64 s ± 1.51 | 453 MB | 0.055 s ± 0.027 | 43 MB |

helm's spread is wide on this single-node test cluster (3.3 to 7.9 s at 986 releases); reel stays flat. On a real EKS namespace with fatter releases the gap is larger still
(481 releases: 5.0 s and 1.3 GB for helm, above).

