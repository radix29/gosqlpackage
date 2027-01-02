package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/gosmo"
	"github.com/radix29/gosqlpackage/internal/output"
)

// connection is how to reach the database of one side, the source or the target.
type connection struct {
	side    string // Source or Target
	options gosmo.ConnectionOptions
	timeout time.Duration // to connect; 0 is no limit
}

// defaultConnectTimeout is that of Microsoft.Data.SqlClient.
const defaultConnectTimeout = 15

// timeouts is what the properties say about how long a statement may take.
type timeouts struct {
	command, long time.Duration // 0 is no limit
	lock          int           // milliseconds, as SET LOCK_TIMEOUT takes them; -1 is no limit
}

// connect reads what the command line says about its databases, after the passwords.
// Nothing is dialled.
func (r *Request) connect() error {
	if err := r.readTimeouts(); err != nil {
		return err
	}
	tenant := false
	r.connections = map[string]*connection{}
	for _, side := range []string{"Source", "Target"} {
		file := side + "File"
		text, server := r.values[side+"ConnectionString"], r.values[side+"ServerName"]
		if side == "Target" {
			text = cmp.Or(text, r.profileTarget)
		}
		if text == "" && server == "" || r.values[file] != "" && !r.writesTo(file) {
			continue
		}
		c := &connection{side: side}
		c.options.ApplicationName = "gosqlpackage"
		c.options.SessionInitSQL = fmt.Sprintf("SET LOCK_TIMEOUT %d", r.timeouts.lock)
		c.options.Encrypt = "mandatory"
		param, read := side+"ServerName", c.fromParameters
		if text != "" {
			param, read = side+"ConnectionString", func(r *Request) error { return c.fromString(r, text) }
		}
		if err := read(r); err != nil {
			return err
		}
		if side == "Target" && text == r.profileTarget { // where /TargetDatabaseName: and the profile's are beside it
			c.options.Database = cmp.Or(r.values["TargetDatabaseName"], r.profileDatabase, c.options.Database)
		}
		if c.options.TenantID = r.values["TenantId"]; c.entra() {
			tenant = true
		}
		c.options.ConnectTimeout = cmp.Or(c.timeout, 24*time.Hour) // 0 is gosmo's default
		// It is built only for what it refuses, as an address over named pipes.
		if _, err := c.options.ConnectionString(true); err != nil {
			return usage("", "/%s: %s", param, strings.TrimPrefix(err.Error(), "gosmo: "))
		}
		r.connections[side] = c
	}
	if r.values["TenantId"] != "" && !tenant {
		return usage("Name the method in a connection string, as Authentication=Active Directory Default.",
			"/TenantId is only for a sign-in with Microsoft Entra")
	}
	return nil
}

// entra reports whether the sign-in asks Microsoft Entra, which an access token does
// not.
func (c *connection) entra() bool {
	switch c.options.Auth {
	case gosmo.AuthSQLServer, gosmo.AuthWindows, gosmo.AuthEntraServicePrincipalAccessToken:
		return false
	}
	return true
}

func (c *connection) fromParameters(r *Request) error {
	value := func(name string) string { return r.values[c.side+name] }
	o := &c.options
	o.Server, o.Database, o.User = value("ServerName"), value("DatabaseName"), value("User")
	o.Password = r.SourcePassword
	if c.side == "Target" {
		o.Password = r.TargetPassword
	}
	if v := value("EncryptConnection"); v != "" {
		o.Encrypt = encryptModes[foldKeyword(v)]
	}
	o.TrustServerCertificate = r.Is(c.side + "TrustServerCertificate")
	o.HostNameInCertificate = value("HostNameInCertificate")
	if !c.setTimeout(cmp.Or(value("Timeout"), strconv.Itoa(defaultConnectTimeout))) {
		return usage("It is in seconds; 0 waits without end.", "/%sTimeout:%s is not a valid value", c.side, value("Timeout"))
	}
	if r.values["AccessToken"] != "" {
		return c.token(r, "/"+c.side+"User or its password")
	}
	if o.User == "" {
		// Without a user the sign-in is the one of the operating system, as
		// with Microsoft's.
		o.Auth = gosmo.AuthWindows
		if o.Password != "" {
			o.Password = ""
			r.Warnings = append(r.Warnings, fmt.Sprintf(
				"The %s password has no effect without /%sUser: the sign-in is with Windows authentication.", strings.ToLower(c.side), c.side))
		}
	}
	return nil
}

// token makes the sign-in that of /AccessToken. Beside a login, which other names,
// SqlClient refuses it.
func (c *connection) token(r *Request, other string) error {
	if c.options.User != "" || c.options.Password != "" {
		return usage("Leave out one of them.", "/AccessToken and %s are both given", other)
	}
	c.options.Auth = gosmo.AuthEntraServicePrincipalAccessToken
	c.options.AccessToken = r.values["AccessToken"]
	return nil
}

func (c *connection) setTimeout(seconds string) bool {
	n, err := strconv.ParseInt(seconds, 10, 32)
	c.timeout = time.Duration(n) * time.Second
	return err == nil && n >= 0
}

var (
	encryptModes = map[string]string{
		"true": "mandatory", "yes": "mandatory", "mandatory": "mandatory",
		"false": "optional", "no": "optional", "optional": "optional", "strict": "strict",
	}
	truths = map[string]bool{"true": true, "yes": true, "false": false, "no": false}

	// authMethods is the values of Authentication, without their spaces. The two that
	// ask a person to sign in are left out, as /UniversalAuthentication is.
	authMethods = map[string]gosmo.AuthMethod{
		"sqlpassword":                     gosmo.AuthSQLServer,
		"activedirectorypassword":         gosmo.AuthEntraPassword,
		"activedirectoryintegrated":       gosmo.AuthEntraIntegrated,
		"activedirectoryserviceprincipal": gosmo.AuthEntraServicePrincipal,
		"activedirectorymanagedidentity":  gosmo.AuthEntraMSI,
		"activedirectorymsi":              gosmo.AuthEntraMSI,
		"activedirectorydefault":          gosmo.AuthEntraDefault,
	}
	unsupportedAuth = []string{"activedirectoryinteractive", "activedirectorydevicecodeflow", "activedirectoryworkloadidentity"}
)

// fromString reads a connection string. No message has a value of it, nor a keyword
// that comes after a password: with a ; in it the rest of one looks like a keyword.
func (c *connection) fromString(r *Request, text string) error {
	param := "/" + c.side + "ConnectionString"
	words, ok := splitConnectionString(text)
	if !ok {
		return usage(`Write Name=Value;Name=Value, and a value with a ; or a quote in it as "…".`, "%s is not a connection string", param)
	}
	c.timeout = defaultConnectTimeout * time.Second
	last := map[string]int{} // of a name that comes more than once the last counts
	password := false
	for i, w := range words {
		name, known := keywordNames[foldKeyword(w.name)]
		if !known {
			if password {
				return usage(`Put a password with a ; in it in quotes.`, "%s: keyword %d is not known", param, i+1)
			}
			hint := ""
			if s := suggest(foldKeyword(w.name), slices.Sorted(maps.Keys(keywordNames))); s != "" {
				hint = "Did you mean " + s + "?"
			}
			return usage(hint, "%s: the keyword %s is not known", param, w.name)
		}
		password = password || name == "password"
		last[name] = i
	}
	values := map[string]string{}
	for i, w := range words {
		name := keywordNames[foldKeyword(w.name)]
		if name == "" || last[name] != i || w.value == "" { // an empty value is the default
			continue
		}
		values[name] = w.value
		word := foldKeyword(w.value)
		if name == "authentication" && slices.Contains(unsupportedAuth, word) {
			return usage("", "%s: Authentication=%s is not supported yet", param, w.value)
		}
		if !c.keyword(name, w.value) {
			return usage("", "%s: the value of %s is not valid or not supported", param, w.name)
		}
		if name == "language" || name == "column encryption" && word != "disabled" {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s: %s has no effect here.", param, w.name))
		}
	}
	return c.finishString(r, param, values)
}

// keyword takes one value. It is false for a value that is wrong, or that nothing
// here can do.
func (c *connection) keyword(name, value string) bool {
	o, ok := &c.options, true
	word := foldKeyword(value)
	switch name {
	case "server":
		o.Server = value
	case "database":
		o.Database = value
	case "user":
		o.User = value
	case "password":
		o.Password = value
	case "integrated":
		_, ok = truths[word]
		ok = ok || word == "sspi"
	case "authentication":
		o.Auth, ok = authMethods[word]
	case "timeout":
		ok = c.setTimeout(value)
	case "encrypt":
		o.Encrypt, ok = encryptModes[word]
	case "trust":
		o.TrustServerCertificate, ok = truths[word]
	case "hostname":
		o.HostNameInCertificate = value
	case "application":
		o.ApplicationName = value
	case "serverspn":
		o.ServerSPN = value
	case "intent":
		ok = word == "readonly" || word == "readwrite"
		c.extra("applicationintent", word)
	case "packet":
		n, err := strconv.Atoi(value)
		ok = err == nil && n >= 512 && n <= 32768
		c.extra("packet size", value)
	case "workstation id", "failoverpartner", "failoverpartnerspn", "servercertificate":
		c.extra(name, value)
	case "refused":
		ok = false
	case "local instance":
		on, known := truths[word]
		ok = known && !on
	}
	return ok
}

func (c *connection) extra(name, value string) {
	if c.options.ExtraParams == nil {
		c.options.ExtraParams = url.Values{}
	}
	c.options.ExtraParams.Set(name, value)
}

// finishString chooses the sign-in, once all of the string is known.
func (c *connection) finishString(r *Request, param string, values map[string]string) error {
	o := &c.options
	word := foldKeyword(values["integrated"])
	integrated := word == "sspi" || truths[word]
	login := o.User != "" || o.Password != ""
	switch {
	case o.Server == "":
		return usage("", "%s names no server", param)
	case integrated && values["authentication"] != "":
		return usage("Leave out one of them.", "%s has both Authentication and Integrated Security", param)
	case integrated && login:
		return usage("Leave out one of them.", "%s has both a login and Integrated Security", param)
	case r.values["AccessToken"] != "":
		if integrated || values["authentication"] != "" {
			return usage("Leave out one of them.", "/AccessToken is given, and %s has another sign-in", param)
		}
		return c.token(r, "a login in "+param)
	case integrated:
		o.Auth = gosmo.AuthWindows
	case o.Auth == gosmo.AuthEntraMSI:
		o.ClientID, o.User = o.User, "" // of a user-assigned identity
	case o.Auth == gosmo.AuthSQLServer && o.User == "":
		return output.NewError(output.CodeAuthFailed, param+" has no login", "Add User ID and Password, or Integrated Security=True.")
	}
	return nil
}

func (r *Request) readTimeouts() error {
	seconds := func(name string) int {
		text := r.property(name)
		if findProperty(r.Action, name) == nil && name != "LongRunningCommandTimeout" { // DriftReport takes no property
			text = findProperty(Publish, name).def
		}
		n, _ := strconv.Atoi(text) // checkProperties has read it
		return n
	}
	command := seconds("CommandTimeout")
	if command < 0 {
		return usage("It is in seconds; 0 waits without end.", "/p:CommandTimeout=%d is not a valid value", command)
	}
	r.timeouts = timeouts{
		command: time.Duration(command) * time.Second,
		// Microsoft's takes a negative one, and a negative lock timeout that is not -1.
		long: time.Duration(max(seconds("LongRunningCommandTimeout"), 0)) * time.Second,
		lock: max(min(seconds("DatabaseLockTimeout"), math.MaxInt32/1000)*1000, -1),
	}
	return nil
}

func withLimit(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if d == 0 {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}

// database is the connection of a side that the action cannot do without.
func (r *Request) database(side string) (*connection, error) {
	c := r.connections[side]
	switch {
	case c == nil:
		return nil, usage(helpHint, "the %s action needs /%sServerName:", r.Action, side)
	case c.options.Database == "":
		return nil, usage("In a connection string it is Initial Catalog.", "the %s action needs /%sDatabaseName:", r.Action, side)
	}
	return c, nil
}

// open connects. The error has the code of what went wrong.
func (c *connection) open(ctx context.Context) (*gosmo.Server, error) {
	slog.Info("connecting", "side", c.side, "server", objectName(c.options.Server), "database", objectName(c.options.Database),
		"auth", c.options.Auth.String(), "encrypt", c.options.Encrypt, "trustServerCertificate", c.options.TrustServerCertificate,
		"timeout", c.timeout)
	start := time.Now()
	dial, cancel := withLimit(ctx, c.timeout)
	defer cancel()
	s, err := gosmo.Connect(dial, c.options)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("connect: %w", ctx.Err())
		}
		return nil, c.failure(err, errors.Is(dial.Err(), context.DeadlineExceeded))
	}
	slog.Info("connected", "side", c.side, "version", s.Info().ProductVersion, "edition", s.Info().Edition, "elapsed", time.Since(start))
	return s, nil
}
