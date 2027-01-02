package ddl

import (
	"regexp"
	"strings"

	"github.com/radix29/gosmo/tsql"
	"github.com/radix29/gosqlpackage/dac/model"
)

var sidLiteral = regexp.MustCompile(`^0x([0-9A-Fa-f]{2})+$`)

// login makes one that the server does not have, and leaves one that it has as it
// is, as Microsoft's Import does. The password is that of the package: Extract puts a
// random one there, so that an administrator has to set another.
//
// Azure SQL Database takes a login only in master, alone in its batch, and without
// options but the SID.
func (b *builder) login(l model.Login) {
	azure := b.target.Azure
	if azure {
		b.refuse(l.IsMappedToWindowsLogin, "a Windows login in Azure SQL Database")
		b.refuse(l.IsPasswordMustChange || l.IsCheckExpirationOn || l.DefaultDatabase != "" || l.DefaultLanguage != "", "the options of a login in Azure SQL Database")
	}
	name := b.name(l.Name, 1)
	sql := "CREATE LOGIN " + name
	var options []string
	if l.IsMappedToWindowsLogin {
		if l.Password != "" || l.Sid != "" || l.IsPasswordMustChange || l.IsCheckExpirationOn {
			b.invalid("a Windows login with the options of a password")
		}
		sql += " FROM WINDOWS"
	} else {
		if l.Password == "" {
			b.unsupported("a login without a password")
		}
		password := "PASSWORD = " + tsql.QuoteLiteral(l.Password)
		if l.IsPasswordMustChange {
			password += " MUST_CHANGE"
		}
		options = append(options, password)
		if l.Sid != "" {
			if !sidLiteral.MatchString(l.Sid) {
				b.invalid("the SID %q", l.Sid)
			}
			options = append(options, "SID = "+l.Sid)
		}
	}
	if l.DefaultDatabase != "" {
		options = append(options, "DEFAULT_DATABASE = "+tsql.QuoteName(l.DefaultDatabase))
	}
	if l.DefaultLanguage != "" {
		options = append(options, "DEFAULT_LANGUAGE = "+tsql.QuoteName(l.DefaultLanguage))
	}
	if l.IsCheckExpirationOn {
		options = append(options, "CHECK_EXPIRATION = ON")
	}
	if !l.IsCheckPolicyOn && !l.IsMappedToWindowsLogin && !azure {
		options = append(options, "CHECK_POLICY = OFF")
	}
	sql += withPlain(options) + ";"
	if azure {
		sql = "EXEC (" + tsql.QuoteLiteral(sql) + ");"
		if l.IsDisabled {
			sql += "\n\tEXEC (" + tsql.QuoteLiteral("ALTER LOGIN "+name+" DISABLE;") + ");"
		}
		s := b.add("IF NOT EXISTS (SELECT 1 FROM sys.sql_logins WHERE name = " + tsql.QuoteLiteral(b.lastName(l.Name)) + ")\nBEGIN\n\t" + sql + "\nEND;")
		s.Master, s.Secret = true, true
		return
	}
	if l.IsDisabled {
		sql += "\n\tALTER LOGIN " + name + " DISABLE;"
	}
	b.add("IF SUSER_ID(" + tsql.QuoteLiteral(b.lastName(l.Name)) + ") IS NULL\nBEGIN\n\t" + sql + "\nEND;").Secret = l.Password != ""
}

func withPlain(options []string) string {
	if len(options) == 0 {
		return ""
	}
	return " WITH " + strings.Join(options, ", ")
}

func (b *builder) user(u model.User) {
	name := b.name(u.Name, 1)
	sql := "CREATE USER " + name
	var options []string
	if u.IsWithoutLogin != (u.AuthenticationType == model.AuthenticationNone) {
		b.unsupported("a user without a login of authentication type %d", int(u.AuthenticationType))
	}
	if u.Password != "" && u.AuthenticationType != model.AuthenticationDatabase {
		b.invalid("a password for a user of authentication type %d", int(u.AuthenticationType))
	}
	switch u.AuthenticationType {
	case model.AuthenticationNone:
		sql += " WITHOUT LOGIN"
	case model.AuthenticationInstance, model.AuthenticationWindows:
		if u.Login.Name() == "" {
			b.unsupported("a user whose login is not known")
			break
		}
		sql += " FOR LOGIN " + b.name(u.Login.Name(), 1)
	case model.AuthenticationDatabase:
		if u.Password == "" {
			b.unsupported("a contained user without a password")
		}
		options = append(options, "PASSWORD = "+tsql.QuoteLiteral(u.Password))
	case model.AuthenticationExternal:
		b.since(16, "2022", "a user of Microsoft Entra ID")
		sql += " FROM EXTERNAL PROVIDER"
	default:
		b.unsupported("authentication type %d", int(u.AuthenticationType))
	}
	if s := u.DefaultSchema.Name(); s != "" {
		options = append(options, "DEFAULT_SCHEMA = "+b.name(s, 1))
	}
	if u.DefaultLanguage != "" {
		options = append(options, "DEFAULT_LANGUAGE = "+tsql.QuoteName(u.DefaultLanguage))
	}
	b.add(sql + withPlain(options) + ";").Secret = u.Password != ""
	if !b.granted.kept && !b.granted.connect[b.element] {
		b.add("REVOKE CONNECT FROM " + name + ";") // CREATE USER grants it
	}
}

func (b *builder) role(r model.Role) {
	sql := "CREATE ROLE " + b.name(r.Name, 1)
	if r.Authorizer != nil {
		sql += " AUTHORIZATION " + b.name(r.Authorizer.Name, 1)
	}
	b.add(sql + ";")
}

// applicationRole has the password of the package, as a login: that of Extract nobody knows.
func (b *builder) applicationRole(r model.ApplicationRole) {
	if r.Password == "" {
		b.unsupported("an application role without a password")
	}
	sql := "CREATE APPLICATION ROLE " + b.name(r.Name, 1) + " WITH PASSWORD = " + tsql.QuoteLiteral(r.Password)
	if s := r.DefaultSchema.Name(); s != "" {
		sql += ", DEFAULT_SCHEMA = " + b.name(s, 1)
	}
	b.add(sql + ";").Secret = true
}

func (b *builder) roleMembership(m model.RoleMembership) {
	b.add("ALTER ROLE " + b.name(m.Role.Name, 1) + " ADD MEMBER " + b.name(m.Member.Name, 1) + ";")
}
