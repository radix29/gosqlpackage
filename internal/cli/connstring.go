package cli

import (
	"strings"
	"unicode"
)

// keyword is one Name=Value of a connection string.
type keyword struct{ name, value string }

// splitConnectionString cuts a connection string as Microsoft.Data.SqlClient was
// seen to: a value in '…' or "…" may hold anything, a quote in it doubled; one in
// a name or inside an unquoted value is only a character, and == in a name is an
// equals sign. ok is false for what is not Name=Value.
func splitConnectionString(s string) (out []keyword, ok bool) {
	for {
		s = strings.TrimLeftFunc(s, func(c rune) bool { return c == ';' || unicode.IsSpace(c) })
		if s == "" {
			return out, true
		}
		var name strings.Builder
		for {
			before, after, found := strings.Cut(s, "=")
			if !found {
				return out, false
			}
			name.WriteString(before)
			s = after
			if s, found = strings.CutPrefix(s, "="); !found {
				break
			}
			name.WriteByte('=')
		}
		k := keyword{name: strings.TrimSpace(name.String())}
		if k.name == "" {
			return out, false
		}
		s = strings.TrimLeftFunc(s, unicode.IsSpace)
		if s != "" && (s[0] == '"' || s[0] == '\'') {
			if k.value, s, ok = cutQuoted(s); !ok {
				return out, false
			}
		} else {
			k.value, s, _ = strings.Cut(s, ";")
			k.value = strings.TrimSpace(k.value)
		}
		out = append(out, k)
	}
}

// cutQuoted takes the value from the front of s, which starts with its quote, and
// gives what comes after the semicolon behind it.
func cutQuoted(s string) (value, rest string, ok bool) {
	quote := s[:1]
	var b strings.Builder
	for s = s[1:]; ; {
		before, after, found := strings.Cut(s, quote)
		if !found {
			return "", "", false
		}
		b.WriteString(before)
		if s, found = strings.CutPrefix(after, quote); !found {
			break
		}
		b.WriteString(quote)
	}
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	if s != "" && s[0] != ';' {
		return "", "", false
	}
	return b.String(), s, true
}

// keywordNames gives the keywords of Microsoft.Data.SqlClient, without their spaces,
// the name that connection.keyword knows them by.
var keywordNames = map[string]string{
	"datasource": "server", "server": "server", "address": "server", "addr": "server", "networkaddress": "server",
	"initialcatalog": "database", "database": "database",
	"userid": "user", "uid": "user", "user": "user",
	"password": "password", "pwd": "password",
	"integratedsecurity": "integrated", "trusted_connection": "integrated",
	"authentication": "authentication",
	"connecttimeout": "timeout", "connectiontimeout": "timeout", "timeout": "timeout",
	"encrypt":                "encrypt",
	"trustservercertificate": "trust",
	"hostnameincertificate":  "hostname",
	"applicationname":        "application", "app": "application",
	"serverspn": "serverspn",

	// To the driver as they are.
	"applicationintent": "intent",
	"packetsize":        "packet",
	"workstationid":     "workstation id", "wsid": "workstation id",
	"failoverpartner": "failoverpartner", "failoverpartnerspn": "failoverpartnerspn",
	"servercertificate": "servercertificate",

	// They would change what the session does.
	"currentlanguage": "language", "language": "language", "columnencryptionsetting": "column encryption",
	"attachdbfilename": "refused", "extendedproperties": "refused", "initialfilename": "refused",
	"userinstance": "local instance",

	// The pool and the retries of SqlClient. The driver dials all addresses of a
	// host at once, as with MultiSubnetFailover=True, unless told not to.
	"pooling": "", "minpoolsize": "", "maxpoolsize": "", "poolblockingperiod": "",
	"loadbalancetimeout": "", "connectionlifetime": "", "enlist": "", "transactionbinding": "",
	"multipleactiveresultsets": "", "multisubnetfailover": "", "persistsecurityinfo": "",
	"connectretrycount": "", "connectretryinterval": "", "commandtimeout": "",
	"typesystemversion": "", "ipaddresspreference": "", "replication": "",
	"attestationprotocol": "", "enclaveattestationurl": "",
}

// foldKeyword is a keyword or a value of a fixed set as the tables here have it.
func foldKeyword(s string) string { return strings.ToLower(strings.ReplaceAll(s, " ", "")) }
