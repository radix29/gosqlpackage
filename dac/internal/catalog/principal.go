package catalog

import (
	"crypto/rand"
	"strings"

	"github.com/radix29/gosqlpackage/dac/model"
)

// principal is a user or a role.
type principal struct {
	id         int
	name, kind string // as type in sys.database_principals
}

// Principals and schemas that every database has are below and above those of users.
const firstOfUser, firstOfRole = 5, 16384

func isBuiltIn(id int) bool { return id < firstOfUser || id >= firstOfRole }

// entry refers to a principal.
func (p principal) entry() model.Entry {
	if isBuiltIn(p.id) {
		return builtIn(p.name)
	}
	return refer(model.JoinName(p.name))
}

func (r *reader) principal(id int) (principal, error) {
	p, ok := r.principalByID[id]
	if !ok {
		return p, changed("principal", id)
	}
	return p, nil
}

// principals reads users with their logins, roles and application roles. A login of the server
// is in the package only if a user has it, and with little else than its name.
func (r *reader) principals() error {
	r.principalByID = map[int]principal{}
	// Azure SQL Database keeps its logins in master, out of reach.
	logins := `sys.server_principals l ON l.sid = p.sid AND l.type IN ('S', 'U', 'G', 'E', 'X')`
	if r.azure {
		logins = `(SELECT CONVERT(varbinary(85), NULL) AS sid, CONVERT(sysname, NULL) AS name, CONVERT(char(1), NULL) AS type, CONVERT(bit, 0) AS is_disabled, CONVERT(sysname, NULL) AS default_language_name) l ON l.sid = p.sid`
	}
	type owned struct {
		role  *model.Element
		owner int
	}
	var owners []owned
	seen := map[string]bool{} // logins
	err := r.query("users and roles", `
SELECT p.principal_id, p.name, RTRIM(p.type), ISNULL(p.owning_principal_id, 0), p.authentication_type, ISNULL(p.default_schema_name, N''), ISNULL(s.schema_id, 0), ISNULL(s.name, N''),
	ISNULL(p.default_language_name, N''), ISNULL(SUSER_SNAME(p.sid), N''), ISNULL(l.name, N''), ISNULL(RTRIM(l.type), ''), ISNULL(l.is_disabled, 0), ISNULL(l.default_language_name, N'')
FROM sys.database_principals p LEFT JOIN sys.schemas s ON s.name = p.default_schema_name
LEFT JOIN `+logins+` ORDER BY p.principal_id`, func(scan func(...any) error) error {
		var p principal
		var owner, authentication, schemaID int
		var defaultSchema, schema, language, loginName string
		var login struct {
			name, kind, language string
			disabled             bool
		}
		if err := scan(&p.id, &p.name, &p.kind, &owner, &authentication, &defaultSchema, &schemaID, &schema, &language, &loginName,
			&login.name, &login.kind, &login.disabled, &login.language); err != nil {
			return err
		}
		r.principalByID[p.id] = p
		if isBuiltIn(p.id) {
			return nil
		}
		path := model.JoinName(p.name)
		inSchema := func(e *model.Element) {
			switch {
			case defaultSchema == "" || defaultSchema == "dbo":
			case schema == "":
				relate(e, "DefaultSchema", missing(model.JoinName(defaultSchema), "SqlSchema"))
			default:
				relate(e, "DefaultSchema", schemaEntry(schemaID, schema))
			}
		}
		switch p.kind {
		case "R":
			owners = append(owners, owned{r.add("SqlRole", path), owner})
			return nil
		case "A":
			e := r.add("SqlApplicationRole", path)
			set(e, "Password", password())
			inSchema(e)
			return nil
		case "S", "U", "G", "E", "X":
		default:
			r.refuse("SqlUser", path, notKnown("a user of a certificate or a key"))
			return nil
		}
		e := r.add("SqlUser", path)
		ofLogin := model.AuthenticationType(authentication) == model.AuthenticationInstance || model.AuthenticationType(authentication) == model.AuthenticationWindows
		if ofLogin && r.o.IgnoreLogins {
			authentication = int(model.AuthenticationNone)
		}
		if model.AuthenticationType(authentication) == model.AuthenticationInstance && loginName != "" {
			setScript(e, "LoginIdentifierScript", loginName)
		}
		setBool(e, "IsWithoutLogin", model.AuthenticationType(authentication) == model.AuthenticationNone, false)
		setInt(e, "AuthenticationType", authentication, 0)
		if model.AuthenticationType(authentication) == model.AuthenticationDatabase {
			set(e, "Password", password())
			if language != "" {
				set(e, "DefaultLanguage", language)
			}
		}
		inSchema(e)
		switch {
		case !ofLogin:
			return nil
		case r.o.IgnoreLogins: // the login is in the package all the same
		case login.name != "" && r.o.IgnoreServerObjects:
			relate(e, "Login", missing(model.JoinName(login.name), "SqlLogin"))
		case login.name != "":
			relate(e, "Login", refer(model.JoinName(login.name)))
		case loginName != "": // a Windows account that is no login
			relate(e, "Login", missing(model.JoinName(loginName), "SqlLogin"))
			return nil
		default:
			e.Annotations = append(e.Annotations, &model.Annotation{Type: annUndeployable})
			return nil
		}
		if login.name == "" || r.o.IgnoreServerObjects || seen[login.name] {
			return nil
		}
		seen[login.name] = true
		l := r.add("SqlLogin", model.JoinName(login.name))
		if login.kind == "S" {
			set(l, "Password", password())
		} else {
			set(l, "IsMappedToWindowsLogin", "True")
			if login.language != "" {
				set(l, "DefaultLanguage", login.language)
			}
			set(l, "IsCheckPolicyOn", "False")
		}
		setBool(l, "IsDisabled", login.disabled, false)
		return nil
	})
	if err != nil {
		return err
	}
	for _, o := range owners {
		p, err := r.principal(o.owner)
		if err != nil {
			return err
		}
		relate(o.role, "Authorizer", p.entry())
	}
	return nil
}

// password is one that nobody knows, as in Extract's packages: the real one is not to be had.
// It has what the policy of a server asks for.
func password() string { return rand.Text() + strings.ToLower(rand.Text()) + "7!" }

func (r *reader) memberships() error {
	const dbo = 1 // always in db_owner
	return r.query("members of roles", `
SELECT role_principal_id, member_principal_id FROM sys.database_role_members ORDER BY role_principal_id, member_principal_id`, func(scan func(...any) error) error {
		var roleID, memberID int
		if err := scan(&roleID, &memberID); err != nil {
			return err
		}
		if memberID == dbo {
			return nil
		}
		role, err := r.principal(roleID)
		if err != nil {
			return err
		}
		member, err := r.principal(memberID)
		if err != nil {
			return err
		}
		e := r.add("SqlRoleMembership", "")
		relate(e, "Member", member.entry())
		relate(e, "Role", role.entry())
		return nil
	})
}

func (r *reader) schemas() error {
	r.schemaNames = map[int]string{}
	return r.query("schemas", "SELECT schema_id, name, principal_id FROM sys.schemas ORDER BY schema_id", func(scan func(...any) error) error {
		var id, ownerID int
		var name string
		if err := scan(&id, &name, &ownerID); err != nil {
			return err
		}
		r.schemaNames[id] = name
		if isBuiltIn(id) {
			return nil
		}
		owner, err := r.principal(ownerID)
		if err != nil {
			return err
		}
		relate(r.add("SqlSchema", model.JoinName(name)), "Authorizer", owner.entry())
		return nil
	})
}

// schema refers to a schema. Those that every database has are not in a package.
func (r *reader) schema(id int) model.Entry { return schemaEntry(id, r.schemaNames[id]) }

func schemaEntry(id int, name string) model.Entry {
	if isBuiltIn(id) {
		return builtIn(name)
	}
	return refer(model.JoinName(name))
}

// missing is an entry for a name that nothing has; kind is what could have it.
func missing(name, kind string) model.Entry {
	return model.Entry{Unresolved: []*model.Annotation{unresolvedName(name, kind)}}
}

func unresolvedName(name, kind string) *model.Annotation {
	return &model.Annotation{Type: annUnresolved, Name: name, Properties: []model.Property{{Name: "TargetTypeStorage", Value: kind}}}
}
