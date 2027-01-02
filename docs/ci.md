# CI

Owner decision K-226 (13 Dec 2026): the CI of this repository runs locally on the Mac mini. The GitHub Actions
workflow `.github/workflows/ci.yml` is only started by hand (`workflow_dispatch`); pull requests and pushes to
`main` do not use Actions minutes.

## Running it

```sh
scripts/ci-local.sh [--quick] [--post <PR number>] [ref]    # default ref: HEAD
```

Every job runs in its own container of the image `iptv-os-ci` (built from the tested commit's `ci/Dockerfile`
whenever that file changed). The repository's git directory is mounted read-only and the commit is cloned
inside, so the working tree is not touched; only committed changes are tested.

| Job | What runs | As on GitHub |
|---|---|---|
| `go` | `scripts/ci.sh`: gofmt, vet, tests with the race detector (chaos tests included), build; FFmpeg installed | `go` |
| `panel` | `scripts/ci-panel.sh` with `CI=true`, a Postgres 18 and a Redis server in the container | `panel` |
| `pkg-amd64`, `pkg-arm64` | `panel/scripts/check-package.sh <arch>` | `package` |

`--quick` runs `go` and `panel` only. The output ends with one line per job (`PASS` or `FAIL` and the time) and
the last 60 lines of each failed job's log; the exit status is non-zero if any job failed or `--post` could not
comment. One difference from GitHub: `go`, `panel` and the package builds run on the Mac's arm64 Linux machine
(GitHub's runners are amd64); the packages are cross-built for both architectures either way. The image is rebuilt when `ci/Dockerfile` changes, not when its base images move
(`docker rmi iptv-os-ci` forces a rebuild). All logs of a run are
kept in `~/.cache/iptv-os-ci/<date>-<commit>/` (the last 20 runs).

The on-screen messages have a longer set of tests with real FFmpeg (about twelve minutes, needs a quiet computer):
`IPTV_CARD_LONG=1 go test -timeout 20m -run TestCard ./internal/engine/agent`. Run it after a change to
`internal/engine/card` or the agent's `card*.go`; the `go` job runs the short set.

The jobs run in two lanes (`go`, `pkg-amd64`, `pkg-arm64` | `panel`), because OrbStack's Linux machine
has 12 GB and more Go builds at once get the compiler killed. `IPTVOS_CI_LANES=1` runs the jobs one after another,
`IPTVOS_CI_GO_P` sets `go build -p` per job (default 6). The Go module and build caches, the npm cache and the
downloaded third-party archives are the named volumes `iptv-os-ci-gocache`, `iptv-os-ci-gomod`, `iptv-os-ci-npm`
and `iptv-os-ci-thirdparty`.

## Merge gate

A PR is merged when `scripts/ci-local.sh` passed on its head commit and the result is in the PR:
`--post <PR number>` comments it with `gh pr comment`, or the summary lines are pasted into the PR description. A result for an older commit of the PR
does not count; the comment says when the tested commit is not the PR's head. `--quick` is enough for a small PR;
one that touches the package layout (`panel/deploy`, `panel/scripts/check-package.sh`) or
`ci/Dockerfile` needs the full run.
