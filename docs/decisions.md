# Settled: do not re-raise

Decisions about the design are in `docs/plan.md` § Decisions the plan makes and
§ Settled questions. Others and accepted limitations go here.

- **The command-line reader is hand-written**: Microsoft's syntax, as observed.
- **A password may be given on the command line** (`docs/plan.md` S1).
- **From SQL Server 2016, a sequence that gave only its first value starts again
  with it**: the package does not tell it from an unused one.
