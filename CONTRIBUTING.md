# Contributing

Open an issue to discuss a feature or a non-trivial fix before sending a pull
request. Check `docs/open-threads.md` and `docs/decisions.md` first.

## Checks

```sh
gofmt -w . && go vet ./... && go vet -tags livedb ./...
staticcheck ./... && deadcode -test -tags livedb ./...   # must stay clean
go test ./...
```

Green tests are not verification; see `docs/testing.md`.

## Pull requests

- One logical change per PR, with tests for new behaviour.
- A pull request must not depend on unpushed library code.
- Nothing may come from decompiling DacFx or from unlicensed projects.

## Security

Do not report vulnerabilities in a public issue. Use GitHub's private
vulnerability reporting on the repository's Security tab.

## Licence

GPL-3.0-or-later (see `LICENSE`). By contributing you agree that your
contribution is licensed under the same terms.
