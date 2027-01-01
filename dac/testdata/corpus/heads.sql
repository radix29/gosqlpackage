-- Heads of modules, written every way the server takes them, but for what makes
-- Microsoft's tool alter a module that is equal to its own package: a persisted computed
-- column or an index in a returned table, a constraint there that is not written as the
-- server would, RECOMPILE with FOR REPLICATION, and parameters of a renamed procedure.
-- dac/internal/module/module_test.go has those.
CREATE SCHEMA part;
GO
CREATE TYPE dbo.Ids AS TABLE (id int NOT NULL);
CREATE TYPE dbo.[as] FROM varchar(10);
CREATE XML SCHEMA COLLECTION dbo.Notes AS N'<xsd:schema xmlns:xsd="http://www.w3.org/2001/XMLSchema"><xsd:element name="n" type="xsd:string"/></xsd:schema>';
CREATE TABLE dbo.T (id int NOT NULL CONSTRAINT PK_T PRIMARY KEY, v varchar(20) NULL);
GO
-- /* not a block comment
/* a /* nested */ AS */ CREATE
OR ALTER /* x */ PROC/**/dbo . -- AS
[Odd ]] AS] /* AS */(@a int, @b AS int = 3)AS/* body */SELECT @a AS a, @b AS b;
GO
create or alter proc Bare as select 1 as one
GO
CREATE PROCEDURE part."Quoted ""AS""" @a int AS SELECT @a AS a;
GO
CREATE PROCEDURE dbo.Types
	@a dec(5, 2) = -1.5, @b double precision = 1e-5, @c national character varying(20) = N'a
b', @d char varying (5) = abc, @e varchar(max) = [b c], @f varbinary ( max ) = 0x1F, @g [dbo].[as] = 'as', @h sysname = "it's",
	@i xml(CONTENT dbo.Notes) = N'<n/>', @j dbo.Ids READONLY, @k national text = N'', @l sys.int = - 1, @m float = -.5E+3, @n money = -$1,
	@o binary varying(3) = 0x, @p nvarchar(5)=N'='/* , @no int = 1 */, @q datetimeoffset(3) = '2024-01-02' , @r [decimal](9) = 1.,
	@s character(3) = Null, @t geography = NULL, @u rowversion = NULL, @äß#$_ int = 1, @ int = 2, @@w int = - 1, @x "int" = 1 OUT,
	@y datetime = {d '2024-01-02'}, @z int = @@SPID, @aa money = € 2, @bb money = -$ 1, @cc int = 1e, @dd varchar(9) = DEFAULT, @ee int = -/* - */3, @ff DOUBLE PRECISION(5) = 1.5
AS SELECT 1 AS one;
GO
CREATE PROCEDURE dbo.Outs (@a int OUTPUT, @b int = NULL OUT, @c CURSOR VARYING OUTPUT, @d int NULL, @e int NULL = 1 output, @f varchar(9) = output, @g varchar(9) = [out] OUT, @h varchar(9) = readonly)
WITH RECOMPILE, EXEC AS SELF AS SELECT 1 AS one;
GO
CREATE PROCEDURE dbo.Replicated FOR REPLICATION AS SELECT 1 AS one;
GO
CREATE PROCEDURE dbo.Numbered;1 @a int = 1 AS SELECT @a AS a;
GO
CREATE FUNCTION dbo.NoAs (@a int, @b AS int = 2) RETURNS int BEGIN RETURN @a + @b END
GO
CREATE FUNCTION dbo.NoAsWith () RETURNS [decimal] (5, 2) WITH CALLED ON NULL INPUT, EXECUTE AS CALLER, SCHEMABINDING BEGIN RETURN 1 END
GO
CREATE FUNCTION dbo.ReturnsAlias (@t dbo.Ids READONLY) RETURNS dbo.[as] AS BEGIN RETURN 'x' END;
GO
CREATE FUNCTION dbo.ReturnsXml () RETURNS xml(dbo.Notes) BEGIN RETURN N'<n/>' END
GO
CREATE FUNCTION dbo.InlineNoAs (@a int) RETURNS TABLE RETURN SELECT @a AS a
GO
CREATE FUNCTION dbo.InlineCte () RETURNS TABLE AS RETURN WITH c AS (SELECT 1 AS a) SELECT a FROM c
GO
CREATE FUNCTION dbo.InlineParens () RETURNS TABLE AS RETURN(SELECT 1 AS a);
GO
CREATE FUNCTION dbo.InlineComment () RETURNS TABLE AS /* c */ RETURN /* d */ (SELECT 1 AS a) -- end
GO
CREATE FUNCTION dbo.InlineAfter () RETURNS TABLE WITH SCHEMABINDING RETURN (SELECT 1 AS a); -- after
GO
CREATE FUNCTION dbo.MultiCte () RETURNS @r TABLE (id int NULL) AS BEGIN WITH c AS (SELECT 1 AS a) INSERT @r (id) SELECT a FROM c; RETURN END
GO
CREATE FUNCTION dbo.MultiNoAs (@a int = 1) RETURNS @r TABLE (id int NOT NULL) BEGIN RETURN END
GO
CREATE FUNCTION dbo.Multi () RETURNS @r
TABLE ( -- the table )
	[id )] int NOT NULL IDENTITY(5, 2) PRIMARY KEY NONCLUSTERED, "b,c" varchar(20) COLLATE Latin1_General_BIN NULL DEFAULT (')') CHECK ([b,c]<>'(,'),
	d AS (LEN([b,c]) + 1), e uniqueidentifier NOT NULL ROWGUIDCOL, g AS ([id )] * 2),
	UNIQUE CLUSTERED ([id )], "b,c" DESC), CHECK ([id )]>(0) OR [b,c] IS NULL)
) WITH SCHEMABINDING AS BEGIN RETURN END
GO
CREATE FUNCTION dbo.MultiAlias () RETURNS @r TABLE (f dbo.[as], g xml(dbo.Notes)) AS BEGIN RETURN END
GO
CREATE FUNCTION dbo.MultiBare () RETURNS @r TABLE (a int DEFAULT ((1)) CHECK ([a]>(1)), b AS a+ 1 /* c */ , "c d" AS/**/-(a), d as cast(a as varchar(9)) + ',' + "a" -- e
	, persisted AS (1), PRIMARY KEY(a), primary_ AS CASE WHEN a = 1 THEN N'not null, x' END) WITH SCHEMABINDING, EXECUTE AS N'dbo' AS BEGIN RETURN END
GO
CREATE VIEW dbo.EndNone AS SELECT 1 AS a
GO
CREATE VIEW dbo.EndSpace AS SELECT 1 AS a  ;  
GO
CREATE VIEW dbo.EndComment AS SELECT 1 AS a -- c
GO
CREATE VIEW dbo.EndBoth AS SELECT 1 AS a /* b */ ; /* c */ -- d
GO
CREATE VIEW dbo.EndTwice AS SELECT 1 AS a;;
GO
CREATE VIEW dbo.EndCheck (a) WITH VIEW_METADATA, SCHEMABINDING AS SELECT id FROM dbo.T WHERE id > 1 /* x */ with/**/check -- y
OPTION ;
GO
CREATE VIEW dbo.EndHint AS SELECT id FROM dbo.T WITH (NOLOCK);
GO
CREATE VIEW dbo.Cte ([a )], "as") AS WITH c AS (SELECT 1 AS a) SELECT a, a AS b FROM c;
GO
CREATE VIEW dbo.Parens AS(SELECT 1 AS a);
GO
CREATE TRIGGER dbo.TR_All ON dbo.T AFTER INSERT , UPDATE,DELETE NOT FOR REPLICATION AS RETURN;
GO
CREATE TRIGGER TR_NoSchema ON T WITH EXEC AS 'dbo' FOR DELETE, INSERT AS RETURN;
GO
CREATE TRIGGER [dbo].[TR as] ON [dbo].[EndHint] INSTEAD/**/OF UPDATE AS RETURN;
GO
CREATE TRIGGER TR_Group ON DATABASE WITH EXECUTE AS CALLER AFTER DDL_SYNONYM_EVENTS,CREATE_RULE AS RETURN;
GO
DISABLE TRIGGER TR_Group ON DATABASE;
GO
CREATE PROCEDURE dbo.Before AS SELECT 1 AS one;
GO
CREATE PROCEDURE Moved AS SELECT 1 AS one;
GO
CREATE VIEW dbo.ViewBefore (a) AS SELECT 1 AS a;
GO
CREATE TABLE dbo.TableBefore (id int);
GO
CREATE TRIGGER dbo.TriggerBefore ON dbo.TableBefore FOR INSERT AS RETURN;
GO
EXEC sys.sp_rename N'dbo.Before', N'After it';
EXEC sys.sp_rename N'dbo.ViewBefore', N'ViewAfter';
EXEC sys.sp_rename N'dbo.TableBefore', N'TableAfter';
EXEC sys.sp_rename N'dbo.TriggerBefore', N'TriggerAfter';
ALTER SCHEMA part TRANSFER dbo.Moved;
GO
-- @since 15
CREATE FUNCTION dbo.InlineOption (@a int) RETURNS int WITH INLINE = OFF, SCHEMABINDING AS BEGIN RETURN @a END
GO
-- @since 15
CREATE FUNCTION dbo.InlineOn (@a int) RETURNS int WITH INLINE=ON,RETURNS NULL ON NULL INPUT AS BEGIN RETURN @a END
GO
-- @since 17
CREATE PROCEDURE dbo.NewTypes @v vector(3) = '[1,2,3]', @j json = '{}', @w vector(3, float32) = NULL AS SELECT 1 AS one;
GO
