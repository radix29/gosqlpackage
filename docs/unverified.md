# Unverified

Checks that could not be run.

- Azure SQL Database and Managed Instance: untested (`docs/plan.md` S4).
- A contained database and user, and a user of Microsoft Entra ID: the statements of
  `dac/ddl` were not run, only compared with those of Microsoft's Script.
- The program has not been run on Windows or macOS.
- Signing in with Windows authentication, Kerberos or Microsoft Entra: only the refusals
  were seen, there being no domain or tenant to test with.
