package ddl

import (
	"slices"
	"strings"
	"testing"

	"github.com/radix29/gosqlpackage/dac/model"
)

func TestCreateBroker(t *testing.T) {
	for _, c := range []struct{ file, element, want string }{
		{"projects/broker", "SqlMessageType [//p/xml]", "CREATE MESSAGE TYPE [//p/xml] AUTHORIZATION [dbo] VALIDATION = VALID_XML WITH SCHEMA COLLECTION [dbo].[Xs];"},
		{"projects/broker", "SqlService [//p/s]", "CREATE SERVICE [//p/s] AUTHORIZATION [dbo] ON QUEUE [dbo].[Plain] ([//p/c], [DEFAULT]);"},
		{"projects/broker", "SqlQueue [dbo].[AsSelf]", "CREATE QUEUE [dbo].[AsSelf];\n" +
			"after rows: ALTER QUEUE [dbo].[AsSelf] WITH ACTIVATION (STATUS = OFF, PROCEDURE_NAME = [dbo].[Act], MAX_QUEUE_READERS = 2, EXECUTE AS SELF);"},
		{"projects/broker", "SqlRoute [full]", "CREATE ROUTE [full] AUTHORIZATION [partner] WITH SERVICE_NAME = N'//p/s', BROKER_INSTANCE = N'D8D4D268-00A3-4C62-8F91-634B89C1E315', LIFETIME = 259200, " +
			"ADDRESS = N'TCP://example.com:4022', MIRROR_ADDRESS = N'TCP://example.org:4022';"},
		{"projects/broker", "SqlRemoteServiceBinding [rsb]", "CREATE REMOTE SERVICE BINDING [rsb] AUTHORIZATION [dbo] TO SERVICE N'//p/it''s' WITH USER = [partner], ANONYMOUS = OFF;"},
		{"projects/broker", "SqlBrokerPriority [bp]", "CREATE BROKER PRIORITY [bp] FOR CONVERSATION SET (CONTRACT_NAME = [//p/c], LOCAL_SERVICE_NAME = [//p/s], REMOTE_SERVICE_NAME = N'//p/away', PRIORITY_LEVEL = 3);"},
		{"17/broker", "SqlSelectiveXmlIndex [dbo].[Sxi].[sxi]", "CREATE SELECTIVE XML INDEX [sxi] ON [dbo].[Sxi] ([x]) WITH XMLNAMESPACES (DEFAULT N'urn:d', N'urn:m' AS [m], N'urn:q''q' AS [q]) FOR ( " +
			"[sql_type] = N'/a/b' AS SQL nvarchar(20), [single] = N'/a/c' AS XQUERY N'xs:double' SINGLETON, [long] = N'/a/m:d' AS XQUERY N'xs:string' MAXLENGTH(30) SINGLETON, " +
			"[node] = N'/a/e' AS XQUERY N'node()', [plain] = N'/a/g', [dec] = N'/a/h' AS SQL decimal(9, 2) SINGLETON, [attr] = N'/a/q:k/@z' AS SQL int SINGLETON, [ab] = N'/a/n' AS XQUERY N'xs:date' ) " +
			"WITH (PAD_INDEX = ON, FILLFACTOR = 70, ALLOW_ROW_LOCKS = OFF, ALLOW_PAGE_LOCKS = OFF);"},
		{"17/broker", "SqlSelectiveXmlIndex [dbo].[Sxi].[quoted]", "CREATE XML INDEX [quoted] ON [dbo].[Sxi] ([x]) USING XML INDEX [sxi] FOR ([ab]);"},
	} {
		typ, name, _ := strings.Cut(c.element, " ")
		m := corpusModel(t, c.file)
		for _, e := range m.Elements {
			if e.Type != typ || e.Name != name {
				continue
			}
			out, err := New(m, model.Platform{Major: 17}).Create(e)
			if got := text(out); err != nil || oneSpace(got) != oneSpace(c.want) {
				t.Errorf("%s: %v\n%s\nwant\n%s", c.element, err, got, c.want)
			}
		}
	}
}

func oneSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

func TestBrokerRefusals(t *testing.T) {
	m := corpusModel(t, "projects/broker")
	for _, e := range m.Elements {
		_, err := New(m, model.Platform{Azure: true}).Create(e)
		if want := slices.Contains(brokerTypes, e.Type); want != (err != nil) {
			t.Errorf("%s in Azure SQL Database: %v", label(e), err)
		}
	}
	m = corpusModel(t, "17/broker")
	g := New(m, model.Platform{Major: 14})
	queue, table := m.Index().Named("[dbo].[AsOwner]")[0], m.Index().Named("[dbo].[Classified]")[0]
	if _, err := g.Create(table); err == nil || !strings.Contains(err.Error(), "the sensitivity classification of") {
		t.Errorf("a classification on 2017: %v", err)
	}
	for i := range queue.Relationships {
		if r := &queue.Relationships[i]; r.Name == "ActivationProcedure" { // as Extract has one that was dropped
			n := r.Entries[0]
			r.Entries = []model.Entry{{Unresolved: []*model.Annotation{{Type: "PersistedResolvableAnnotation", Name: n.Reference.Name, Properties: []model.Property{{Name: "TargetTypeStorage", Value: "SqlProcedure"}}}}}}
		}
	}
	if _, err := g.Create(queue); err == nil || !strings.Contains(err.Error(), "which is not there") {
		t.Errorf("a queue whose procedure is not there: %v", err)
	}
}
