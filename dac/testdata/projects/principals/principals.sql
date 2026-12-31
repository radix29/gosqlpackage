-- Logins and users with what no package of the test servers has: contained
-- users need a server option, and Windows accounts the domain.
CREATE LOGIN [CONTOSO\someone] FROM WINDOWS WITH DEFAULT_DATABASE = tempdb, DEFAULT_LANGUAGE = Deutsch;
GO
CREATE LOGIN options WITH PASSWORD = 'not-A-secret-1', SID = 0x5C1D0F2E7B3A4C4E9A1B2C3D4E5F6072, CHECK_POLICY = OFF, DEFAULT_LANGUAGE = Deutsch;
GO
CREATE LOGIN expires WITH PASSWORD = 'not-A-secret-1' MUST_CHANGE, CHECK_EXPIRATION = ON;
GO
CREATE USER someone FOR LOGIN [CONTOSO\someone];
GO
CREATE USER contained WITH PASSWORD = 'not-A-secret-1', DEFAULT_SCHEMA = app, DEFAULT_LANGUAGE = Deutsch, SID = 0x0105000000000009030000009A1B2C3D4E5F60725C1D0F2E;
GO
CREATE SCHEMA app AUTHORIZATION contained;
GO
GRANT CONNECT TO contained;
