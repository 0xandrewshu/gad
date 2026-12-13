# Contributing to gad

**Issues are welcome; pull requests aren't open yet.** gad is one person's project for now, and changes fast. A bug
report or an idea helps more than a patch. You're free to fork it (it's under the [MIT License](LICENSE)).

## Report a bug or suggest something

[Open an issue](https://github.com/0xandrewshu/gad/issues/new/choose). For a bug, say what you ran, what you expected
and what happened, with the output of `gad version`. `gad config logs` shows gad's log. Read it before you paste it: it can
quote your plans and paths.

Report a security problem privately, not in an issue: [SECURITY.md](SECURITY.md).

## Build it from source

Needs Go 1.21 or later (it downloads the version `go/go.mod` asks for), Node 22.12 or later, and `make`, on Linux or
macOS.
`make ci` also needs python3, jq and shellcheck. `make test-docker` and the zizmor check (`.github/agents.md`) need Docker.

```sh
make ui dev                  # build the web page and bin/gad, and give this checkout a database of its own
bin/gad serve --db repo      # show the page, reloading as you edit the code
go -C go test ./...          # the tests
```

`--db repo` uses the checkout's own database. Without it, `bin/gad` refuses to create the shared one in `~/.config/gad/`:
only an installed gad does that, so a build from source can't break your real plans.

gad warns that the checkout is untrusted until a parent folder of it is in `trusted_dirs`, under `[delegation]` in
`~/.config/gad/config.toml`. The warning is harmless: [docs/local_gad.md](docs/local_gad.md) explains it.

For all the checks, run `make tools` once, then `make check`. Conventions are in [AGENTS.md](AGENTS.md).
