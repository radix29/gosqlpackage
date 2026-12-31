# SQL projects from rust-sqlpackage

From `tests/fixtures` of <https://github.com/bethmaloney/rust-sqlpackage>, commit
76855d9, MIT (`LICENSE`). Only the sources: Microsoft's SDK builds the packages.

Changed here, since it refused both:

- `temporal_tables/Tables.sql`: `Employee` names its history table (SQL70015).
- `security_objects/Security.sql`: `CREATE LOGIN [AppLogin]` added (SQL71501).
