# gosqlpackage

A portable command-line reimplementation of Microsoft's
[SqlPackage](https://learn.microsoft.com/en-us/sql/tools/sqlpackage/sqlpackage)
in Go: one executable for Linux, macOS and Windows, with no .NET. It takes
SqlPackage's command line and works with its DACPAC and BACPAC files. The goal is
a drop-in replacement that does the same and is much faster.

**Early development.** Today `/Action:Extract`, `/Action:Export`, `/Action:Import`, `/Action:Publish`, `/Action:Script`, `/Action:DeployReport`, `/Action:DriftReport`, `/Action:Inspect` and `/Action:Compare` run
(`docs/cli.md`). There are no releases yet.

```sh
gosqlpackage /Action:Inspect /SourceFile:app.bacpac
gosqlpackage /a:Inspect /sf:app.dacpac /OutputFormat:json
gosqlpackage /a:Extract /ssn:server /sdn:app /su:sa /SourcePasswordEnv:SQL_PASSWORD /tf:app.dacpac
gosqlpackage /a:Export /ssn:server /sdn:app /su:sa /SourcePasswordEnv:SQL_PASSWORD /tf:app.bacpac
gosqlpackage /a:Import /sf:app.bacpac /tsn:server /tdn:app /tu:sa /TargetPasswordEnv:SQL_PASSWORD
gosqlpackage /a:Compare /sf:app.dacpac /tsn:server /tdn:app /tu:sa /TargetPasswordEnv:SQL_PASSWORD
gosqlpackage /a:Script /sf:app.dacpac /tsn:server /tdn:app /tu:sa /TargetPasswordEnv:SQL_PASSWORD /dsp:deploy.sql /drp:report.xml
gosqlpackage /a:Publish /sf:app.dacpac /tsn:server /tdn:app /tu:sa /TargetPasswordEnv:SQL_PASSWORD
gosqlpackage /a:DriftReport /tsn:server /tdn:app /tu:sa /TargetPasswordEnv:SQL_PASSWORD /op:drift.xml
gosqlpackage /?
```

## Building

Go 1.27, with [gosmo](https://github.com/radix29/gosmo) and
[gokit](https://github.com/radix29/gokit) checked out beside this repository
(`go.mod` replaces them during development).

```sh
go build ./cmd/gosqlpackage
scripts/build.sh            # every target, into dist/
```

Targets: `linux`, `darwin` and `windows`, each `amd64` and `arm64`.

## Documentation

| Document | What |
|---|---|
| `docs/cli.md` | command line, output, exit codes |
| `docs/plan.md` | features, design, phases |
| `docs/format.md` | what DACPAC and BACPAC files are |
| `ARCHITECTURE.md` | packages |
| `CONTRIBUTING.md` | checks and pull requests |

## Licence

GPL-3.0-or-later. See `LICENSE`.

Not affiliated with Microsoft.
