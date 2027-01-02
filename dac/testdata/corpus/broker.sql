-- Service Broker, application roles, selective XML indexes and sensitivity
-- classifications: what server.sql has at its plainest.
CREATE USER own WITHOUT LOGIN;
CREATE USER act WITHOUT LOGIN;
GO
CREATE SCHEMA s1;
GO
CREATE XML SCHEMA COLLECTION dbo.Xs AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema"><xsd:element name="a"/></xsd:schema>';
GO
CREATE MESSAGE TYPE [//g/none] VALIDATION = NONE;
CREATE MESSAGE TYPE [//g/empty] AUTHORIZATION own VALIDATION = EMPTY;
CREATE MESSAGE TYPE [//g/xml] VALIDATION = WELL_FORMED_XML;
CREATE MESSAGE TYPE [//g/xs] VALIDATION = VALID_XML WITH SCHEMA COLLECTION dbo.Xs;
-- Names that only differ in what they are of.
CREATE MESSAGE TYPE own VALIDATION = NONE;
CREATE CONTRACT own (own SENT BY ANY);
CREATE CONTRACT [//g/c] AUTHORIZATION own ([//g/none] SENT BY INITIATOR, [//g/empty] SENT BY TARGET, [//g/xs] SENT BY ANY, [DEFAULT] SENT BY ANY);
CREATE CONTRACT [//g/c2] ([//g/xml] SENT BY ANY);
GO
CREATE PROCEDURE s1.Act AS RETURN 0;
GO
CREATE QUEUE dbo.Plain;
CREATE QUEUE s1.AsUser WITH ACTIVATION (STATUS = OFF, PROCEDURE_NAME = s1.Act, MAX_QUEUE_READERS = 5, EXECUTE AS 'act');
CREATE QUEUE dbo.AsSelf WITH STATUS = OFF, ACTIVATION (PROCEDURE_NAME = s1.Act, MAX_QUEUE_READERS = 0, EXECUTE AS SELF);
CREATE QUEUE dbo.AsOwner WITH RETENTION = ON, ACTIVATION (PROCEDURE_NAME = s1.Act, MAX_QUEUE_READERS = 1, EXECUTE AS OWNER), POISON_MESSAGE_HANDLING (STATUS = OFF);
CREATE SERVICE [//g/s] AUTHORIZATION own ON QUEUE dbo.Plain ([//g/c], [DEFAULT]);
CREATE SERVICE [//g/initiator] ON QUEUE s1.AsUser;
CREATE SERVICE [//g/other] ON QUEUE s1.AsUser ([//g/c2]);
CREATE SERVICE own ON QUEUE dbo.AsOwner (own);
CREATE REMOTE SERVICE BINDING rsb TO SERVICE N'//g/s' WITH USER = act, ANONYMOUS = ON;
CREATE REMOTE SERVICE BINDING own AUTHORIZATION own TO SERVICE N'//g/it''s' WITH USER = act;
CREATE BROKER PRIORITY everything FOR CONVERSATION;
CREATE BROKER PRIORITY full_priority FOR CONVERSATION SET (CONTRACT_NAME = [//g/c], LOCAL_SERVICE_NAME = [//g/s], REMOTE_SERVICE_NAME = N'//g/it''s', PRIORITY_LEVEL = 8);
CREATE BROKER PRIORITY own FOR CONVERSATION SET (CONTRACT_NAME = own, LOCAL_SERVICE_NAME = own);
CREATE BROKER PRIORITY of_default FOR CONVERSATION SET (CONTRACT_NAME = [DEFAULT], PRIORITY_LEVEL = 1);
GO
GRANT SEND ON SERVICE::[//g/s] TO act;
GRANT CONTROL ON SERVICE::own TO public;
DENY SEND ON SERVICE::own TO act;
GRANT SEND ON SERVICE::[//g/other] TO act WITH GRANT OPTION;
GRANT REFERENCES ON CONTRACT::[//g/c] TO act;
GRANT REFERENCES ON CONTRACT::own TO act;
GRANT REFERENCES ON MESSAGE TYPE::[//g/xs] TO act;
GRANT ALTER ON MESSAGE TYPE::own TO act;
GRANT ALTER ON REMOTE SERVICE BINDING::own TO act;
GRANT RECEIVE ON dbo.Plain TO act;
GRANT CONTROL ON s1.AsUser TO act;
GO
CREATE APPLICATION ROLE app WITH PASSWORD = 'Gosmo-dac-1!', DEFAULT_SCHEMA = s1;
CREATE APPLICATION ROLE plain WITH PASSWORD = 'Gosmo-dac-1!';
CREATE APPLICATION ROLE nowhere WITH PASSWORD = 'Gosmo-dac-1!', DEFAULT_SCHEMA = nosuch;
GO
CREATE SCHEMA of_app AUTHORIZATION app;
GO
GRANT ALTER ON APPLICATION ROLE::plain TO act;
GRANT CREATE TABLE TO app;
GRANT SELECT ON SCHEMA::s1 TO app;
GO
EXEC sys.sp_addextendedproperty N'x', N'message type', N'MESSAGE TYPE', N'own';
EXEC sys.sp_addextendedproperty N'x', N'contract', N'CONTRACT', N'own';
EXEC sys.sp_addextendedproperty N'x', N'service', N'SERVICE', N'own';
EXEC sys.sp_addextendedproperty N'x', N'binding', N'REMOTE SERVICE BINDING', N'own';
EXEC sys.sp_addextendedproperty N'x', N'user', N'USER', N'own';
EXEC sys.sp_addextendedproperty N'x', N'queue', N'SCHEMA', N'dbo', N'QUEUE', N'Plain';
EXEC sys.sp_addextendedproperty N'x', N'application role', N'USER', N'app';
GO
CREATE PROCEDURE dbo.Sends AS
DECLARE @h uniqueidentifier;
BEGIN DIALOG CONVERSATION @h FROM SERVICE [//g/initiator] TO SERVICE N'//g/s' ON CONTRACT [//g/c];
SEND ON CONVERSATION @h MESSAGE TYPE [//g/none] (N'x');
RECEIVE TOP (1) message_body, conversation_handle FROM dbo.Plain;
SELECT COUNT(*) FROM s1.AsUser;
GO
CREATE VIEW dbo.OverQueue AS SELECT message_type_name, q.status FROM dbo.Plain q;
GO
CREATE SYNONYM dbo.ToQueue FOR dbo.Plain;
GO
CREATE TABLE dbo.Sxi (id int NOT NULL CONSTRAINT PK_Sxi PRIMARY KEY, x xml NULL, y xml NULL);
CREATE SELECTIVE XML INDEX sxi ON dbo.Sxi (x) WITH XMLNAMESPACES (DEFAULT 'urn:d', 'urn:m' AS m, 'urn:q''q' AS q)
	FOR (sql_type = '/a/b' AS SQL nvarchar(20), single = '/a/c' AS XQUERY 'xs:double' SINGLETON, long = '/a/m:d' AS XQUERY 'xs:string' MAXLENGTH(30) SINGLETON,
	node = '/a/e' AS XQUERY 'node()', plain = '/a/g', dec = '/a/h' AS SQL decimal(9,2) SINGLETON, attr = '/a/q:k/@z' AS SQL int SINGLETON, ab = '/a/n' AS XQUERY 'xs:date')
	WITH (PAD_INDEX = ON, FILLFACTOR = 70, ALLOW_ROW_LOCKS = OFF, ALLOW_PAGE_LOCKS = OFF);
CREATE XML INDEX sql_type ON dbo.Sxi (x) USING XML INDEX sxi FOR (sql_type) WITH (FILLFACTOR = 60, PAD_INDEX = ON, ALLOW_ROW_LOCKS = OFF);
CREATE XML INDEX quoted ON dbo.Sxi (x) USING XML INDEX sxi FOR (ab);
CREATE SELECTIVE XML INDEX plain ON dbo.Sxi (y) FOR (a = '/a');
EXEC sys.sp_addextendedproperty N'x', N'index', N'SCHEMA', N'dbo', N'TABLE', N'Sxi', N'INDEX', N'sxi';
GO
CREATE TABLE dbo.Disabled (id int NOT NULL CONSTRAINT PK_Disabled PRIMARY KEY, x xml NULL);
CREATE SELECTIVE XML INDEX sxi ON dbo.Disabled (x) FOR (a = '/a' AS SQL int);
CREATE XML INDEX secondary ON dbo.Disabled (x) USING XML INDEX sxi FOR (a);
ALTER INDEX secondary ON dbo.Disabled DISABLE;
ALTER INDEX sxi ON dbo.Disabled DISABLE;
GO
-- @since 15
CREATE TABLE dbo.Classified (id int NOT NULL, a int NULL, b int NULL, c int NULL, d int NULL, e int NULL, f int SPARSE NULL);
ADD SENSITIVITY CLASSIFICATION TO dbo.Classified.a WITH (LABEL = 'It''s', RANK = NONE);
ADD SENSITIVITY CLASSIFICATION TO dbo.Classified.b WITH (INFORMATION_TYPE = 'Name', RANK = LOW);
ADD SENSITIVITY CLASSIFICATION TO dbo.Classified.c WITH (INFORMATION_TYPE_ID = 'x', RANK = MEDIUM);
ADD SENSITIVITY CLASSIFICATION TO dbo.Classified.d, dbo.Classified.e WITH (LABEL = 'z', LABEL_ID = 'y', RANK = CRITICAL);
ADD SENSITIVITY CLASSIFICATION TO dbo.Classified.f WITH (LABEL = 'only');
GO
