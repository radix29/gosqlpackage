package cli

import (
	"context"
	"crypto/tls"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	mssql "github.com/microsoft/go-mssqldb"
	"github.com/radix29/gosmo"
	"github.com/radix29/gosqlpackage/internal/output"
)

// TestSplitConnectionString has what Microsoft's tool was seen to make of each.
func TestSplitConnectionString(t *testing.T) {
	for text, want := range map[string]string{
		`Database="a""b"`:           `Database=a"b`,
		`Database='a''b'`:           `Database=a'b`,
		`Database='a"b'`:            `Database=a"b`,
		`Database=a"b`:              `Database=a"b`,
		`Database=a'b`:              `Database=a'b`,
		`Database=a=b`:              `Database=a=b`,
		`Data==base=x`:              `Data=base=x`,
		`Database=  a b  `:          `Database=a b`,
		`Database="  a "`:           `Database=  a `,
		`Database=a;Database=`:      `Database=a|Database=`,
		`Database=""`:               `Database=`,
		`;; ;Database=a; ;`:         `Database=a`,
		`"Database"=a`:              `"Database"=a`,
		`DATABASE = a`:              `DATABASE=a`,
		`Database="a;b" ;App=x`:     `Database=a;b|App=x`,
		"Database=a\tb":             "Database=a\tb",
		"":                          "",
		`Database={a;b}`:            "error",
		`Database==x`:               "error",
		`Database='a' b`:            "error",
		`Database`:                  "error",
		`Database=a;=b`:             "error",
		`Database='a`:               "error",
		`Database='a''`:             "error",
		`Database=a;Encrypt="b";;x`: "error",
	} {
		words, ok := splitConnectionString(text)
		var got []string
		for _, w := range words {
			got = append(got, w.name+"="+w.value)
		}
		s := strings.Join(got, "|")
		if !ok {
			s = "error"
		}
		if s != want {
			t.Errorf("%s: %s, want %s", text, s, want)
		}
	}
}

// show is what of a connection the tests compare.
func (c *connection) show() string {
	o := c.options
	s := fmt.Sprintf("%v %s/%s %s:%s %s", o.Auth, o.Server, o.Database, o.User, o.Password, o.Encrypt)
	if o.TrustServerCertificate {
		s += " trust"
	}
	for _, x := range [][2]string{{"host", o.HostNameInCertificate}, {"client", o.ClientID}, {"tenant", o.TenantID}, {"token", o.AccessToken}, {"spn", o.ServerSPN}, {"", o.ExtraParams.Encode()}} {
		if x[1] != "" {
			s += " " + x[0] + "=" + x[1]
		}
	}
	if o.ApplicationName != "gosqlpackage" {
		s += " app=" + o.ApplicationName
	}
	if c.timeout != 15*time.Second {
		s += " " + c.timeout.String()
	}
	return s
}

func TestConnect(t *testing.T) {
	env := Env{Getenv: func(string) string { return "from env" }, Stdin: strings.NewReader("from stdin\n")}
	sql, windows, entra := gosmo.AuthSQLServer.String(), gosmo.AuthWindows.String(), gosmo.AuthEntraDefault.String()
	for _, tc := range []struct {
		line, want string
		warnings   int
	}{
		{"/a:Export|/ssn:tcp:h,1|/sdn:d|/su:u|/sp:p", sql + " tcp:h,1/d u:p mandatory", 0},
		{"/a:Import|/sf:x|/tsn:h|/tdn:d|/tu:u|/TargetPasswordEnv:X", sql + " h/d u:from env mandatory", 0},
		{"/a:Export|/ssn:h|/sdn:d|/su:u|/SourcePasswordStdin", sql + " h/d u:from stdin mandatory", 0},
		{"/a:Export|/ssn:h|/sdn:d|/su:u", sql + " h/d u: mandatory", 0},
		{"/a:Export|/ssn:h|/sdn:d", windows + " h/d : mandatory", 0},
		{"/a:Export|/ssn:h|/sdn:d|/sp:p", windows + " h/d : mandatory", 1},
		{"/a:Export|/ssn:h|/sdn:d|/at:tok", gosmo.AuthEntraServicePrincipalAccessToken.String() + " h/d : mandatory token=tok", 0},
		{"/a:Export|/ssn:h|/sdn:d|/su:u|/sp:p|/sec:False|/stsc:True|/shnic:n|/st:3", sql + " h/d u:p optional trust host=n 3s", 0},
		{"/a:Export|/ssn:h|/sdn:d|/su:u|/sp:p|/sec:Strict|/st:0", sql + " h/d u:p strict 0s", 0},
		{"/a:Export|/scs:Data Source=h;Initial Catalog=d;User ID=u;Password='p;q'", sql + " h/d u:p;q mandatory", 0},
		{"/a:Export|/scs:addr=h;database=x;Database=d;uid=u;pwd=p;encrypt=no;Trust Server Certificate=yes;timeout=0;HostNameInCertificate=n;app=a;ServerSPN=s",
			sql + " h/d u:p optional trust host=n spn=s app=a 0s", 0},
		{"/a:Export|/scs:Server=h;Encrypt=False;Encrypt=;Database=d;UID=u;Connect Timeout=9;Pooling=False;MultipleActiveResultSets=True;Command Timeout=5;Application Intent=ReadOnly;Packet Size=4096;WSID=w",
			sql + " h/d u: mandatory =applicationintent=readonly&packet+size=4096&workstation+id=w 9s", 0},
		{"/a:Export|/scs:Server=h;Database=d;Integrated Security=SSPI;Language=German;Column Encryption Setting=Disabled", windows + " h/d : mandatory", 1},
		{"/a:Export|/scs:Server=h;Database=d;Authentication=Active Directory Default|/tid:t", entra + " h/d : mandatory tenant=t", 0},
		{"/a:Export|/scs:Server=h;Database=d;Authentication=ActiveDirectoryManagedIdentity;User ID=u", gosmo.AuthEntraMSI.String() + " h/d : mandatory client=u", 0},
		{"/a:Export|/scs:Server=h;Database=d|/at:tok", gosmo.AuthEntraServicePrincipalAccessToken.String() + " h/d : mandatory token=tok", 0},
	} {
		r, err := Read(strings.Split(tc.line, "|"), env)
		if err != nil {
			t.Errorf("%s: %v", tc.line, err)
			continue
		}
		side := "Source"
		if r.Action == Import {
			side = "Target"
		}
		c, err := r.database(side)
		if err != nil || len(r.connections) != 1 {
			t.Errorf("%s: %v, %d connections", tc.line, err, len(r.connections))
		} else if got := c.show(); got != tc.want || len(r.Warnings) != tc.warnings {
			t.Errorf("%s:\n%s\nwant\n%s\nwarnings %q", tc.line, got, tc.want, r.Warnings)
		}
	}
	// Next to a package a database has no effect.
	if r, err := Read(strings.Split("/a:Script|/sf:x|/tf:y|/tcs:Server=s;Nope=1", "|"), Env{}); err != nil || len(r.connections) != 0 {
		t.Errorf("a target file: %v, %v", err, r.connections)
	}
}

func TestConnectErrors(t *testing.T) {
	for _, tc := range []struct{ line, message, hint string }{
		{"/ssn:np:h|/sdn:d", "/SourceServerName: server \"np:h\": named pipes", ""},
		{"/ssn:h|/sdn:d|/st:-1", "/SourceTimeout:-1 is not a valid value", ""},
		{"/ssn:h|/sdn:d|/p:CommandTimeout=-1", "/p:CommandTimeout=-1 is not a valid value", ""},
		{"/ssn:h|/sdn:d|/su:u|/at:tok", "/AccessToken and /SourceUser or its password are both given", ""},
		{"/ssn:h|/sdn:d|/su:u|/tid:t", "/TenantId is only for", "Authentication="},
		{"/ssn:h|/sdn:d|/at:tok|/tid:t", "/TenantId is only for", ""},
		{"/scs:Server=h;hunter2", "/SourceConnectionString is not a connection string", ""},
		{"/scs:Database=d;UID=u", "names no server", ""},
		{"/scs:Server=h;Databose=d", "the keyword Databose is not known", "mean database?"},
		{"/scs:Server=h;UID=u;PWD=x;hunter2=3", "keyword 4 is not known", "in quotes"},
		{"/scs:Server=h;Encrypt=hunter2", "the value of Encrypt is not valid", ""},
		{"/scs:Server=h;Encrypt=1", "the value of Encrypt is not valid", ""},
		{"/scs:Server=h;Timeout=-1", "the value of Timeout is not valid", ""},
		{"/scs:Server=h;Packet Size=100", "the value of Packet Size is not valid", ""},
		{"/scs:Server=h;AttachDbFilename=a.mdf", "the value of AttachDbFilename is not valid or not supported", ""},
		{"/scs:Server=h;User Instance=True", "the value of User Instance is not valid or not supported", ""},
		{"/scs:Server=h;Authentication=Active Directory Interactive", "Authentication=Active Directory Interactive is not supported yet", ""},
		{"/scs:Server=h;Authentication=Nope", "the value of Authentication is not valid", ""},
		{"/scs:Server=h;UID=u;PWD=hunter2;Integrated Security=True", "both a login and Integrated Security", ""},
		{"/scs:Server=h;Authentication=Active Directory Default;Integrated Security=True", "both Authentication and Integrated Security", ""},
		{"/scs:Server=h;UID=u|/at:tok", "a login in /SourceConnectionString are both given", ""},
		{"/scs:Server=h;Integrated Security=True|/at:tok", "another sign-in", ""},
		{"/scs:Server=h;Database=d", "/SourceConnectionString has no login", "Integrated Security=True"},
		{"/scs:Server=h;Authentication=Active Directory Password;UID=u", "requires Password", ""},
	} {
		_, err := Read(strings.Split("/a:Export|"+tc.line, "|"), Env{})
		e, ok := err.(*output.Error)
		if !ok || !strings.Contains(e.Message, tc.message) || !strings.Contains(e.Hint, tc.hint) || strings.Contains(e.Message+e.Hint, "hunter2") {
			t.Errorf("%s: %#v", tc.line, err)
		}
	}
	for line, want := range map[string]string{
		"/a:Export|/sdn:d": "the Export action needs /SourceServerName:",
		"/a:Export|/ssn:s": "the Export action needs /SourceDatabaseName:",
		"/a:Export|/scs:Database=a;Server=s;Initial Catalog=": "the Export action needs /SourceDatabaseName:",
		"/a:Export|/scs:Server=s":                             "the Export action needs /SourceDatabaseName:",
	} {
		if strings.Contains(line, "/scs") {
			line += ";UID=u"
		}
		r, err := Read(strings.Split(line, "|"), Env{})
		if err != nil {
			t.Errorf("%s: %v", line, err)
		} else if _, err := r.database("Source"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", line, err)
		}
	}
}

func TestTimeouts(t *testing.T) {
	for line, want := range map[string]timeouts{
		"":                          {command: time.Minute, lock: 60000},
		"/p:CommandTimeout=0":       {lock: 60000},
		"/p:DatabaseLockTimeout=0":  {command: time.Minute},
		"/p:DatabaseLockTimeout=-2": {command: time.Minute, lock: -1},
		"/p:DatabaseLockTimeout=2147483647|/p:LongRunningCommandTimeout=-1": {command: time.Minute, lock: 2147483000},
		"/p:LongRunningCommandTimeout=90":                                   {command: time.Minute, long: 90 * time.Second, lock: 60000},
	} {
		r, err := Read(strings.Split("/a:Export|/ssn:s|"+line, "|"), Env{})
		if err != nil || r.timeouts != want {
			t.Errorf("%s: %v, %+v", line, err, r.timeouts)
		} else if got := r.connections["Source"].options.SessionInitSQL; got != fmt.Sprintf("SET LOCK_TIMEOUT %d", want.lock) {
			t.Errorf("%s: %s", line, got)
		}
	}
	ctx, cancel := timeouts{}.statement(t.Context())
	defer cancel()
	if _, limited := ctx.Deadline(); limited {
		t.Error("0 is a limit")
	}
	ctx, cancel = timeouts{long: time.Nanosecond}.longStatement(t.Context())
	defer cancel()
	<-ctx.Done()
	if e := failure(fmt.Errorf("x: %w", ctx.Err())); e.Code != output.CodeTimeout {
		t.Errorf("a statement out of time: %v", e)
	}
}

type timedOutError struct{}

func (timedOutError) Error() string   { return "i/o timeout" }
func (timedOutError) Timeout() bool   { return true }
func (timedOutError) Temporary() bool { return true }

func TestFailure(t *testing.T) {
	server := func(numbers ...int32) error {
		var e mssql.Error
		for _, n := range numbers {
			m := mssql.Error{Number: n, Class: 14, Message: "m"}
			all := append(e.All, m)
			e = m
			e.All = all
		}
		return fmt.Errorf("gosmo: ping: %w", e)
	}
	general := output.CodeGeneralError
	for _, tc := range []struct {
		err          error
		code, onOpen output.Code // of a statement, and of the connection
	}{
		{server(18456), output.CodeSQLError, output.CodeAuthFailed},
		{server(4060, 18456), output.CodeSQLError, output.CodeNotFound},
		{server(4063), output.CodeSQLError, output.CodeNotFound},
		{server(916), output.CodePermissionDenied, output.CodePermissionDenied},
		{server(300, 297), output.CodePermissionDenied, output.CodePermissionDenied},
		{server(15151), output.CodeNotFound, output.CodeNotFound},
		{server(1222), output.CodeTimeout, output.CodeTimeout},
		{server(208), output.CodeSQLError, output.CodeSQLError},
		{context.DeadlineExceeded, output.CodeTimeout, output.CodeTimeout},
		{&net.OpError{Op: "read", Err: timedOutError{}}, output.CodeTimeout, output.CodeTimeout},
		{&net.OpError{Op: "read", Err: syscall.ECONNRESET}, output.CodeConnectionFailed, output.CodeConnectionFailed},
		{driver.ErrBadConn, output.CodeConnectionFailed, output.CodeConnectionFailed},
		{&tls.CertificateVerificationError{Err: errors.New("x")}, general, output.CodeConnectionFailed},
		{gosmo.ErrNotFound, output.CodeNotFound, output.CodeConnectionFailed},
		{gosmo.ErrDefinitionHidden, output.CodePermissionDenied, output.CodeConnectionFailed},
		{gosmo.ErrUnsupportedVersion, output.CodeUnsupported, output.CodeConnectionFailed},
		{&fs.PathError{Op: "open", Path: "x", Err: syscall.EACCES}, general, output.CodeConnectionFailed},
	} {
		c := &connection{side: "Source"}
		if got, onOpen := failure(tc.err).Code, c.failure(tc.err, false).Code; got != tc.code || onOpen != tc.onOpen {
			t.Errorf("%v: %s, %s", tc.err, got, onOpen)
		}
	}
	if e := (&connection{}).failure(io.EOF, true); e.Code != output.CodeTimeout {
		t.Errorf("out of time: %v", e)
	}
	windows := &connection{side: "Source", options: gosmo.ConnectionOptions{Auth: gosmo.AuthWindows}}
	for err, want := range map[error]output.Code{
		errors.New("no krb5.conf"):                           output.CodeAuthFailed,
		errors.New("TLS Handshake failed: x"):                output.CodeConnectionFailed,
		&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}:  output.CodeConnectionFailed,
		&net.DNSError{Err: "no such host", IsNotFound: true}: output.CodeConnectionFailed,
	} {
		if e := windows.failure(err, false); e.Code != want {
			t.Errorf("Windows authentication, %v: %s", err, e.Code)
		}
	}
	e := (&connection{side: "Target"}).failure(errors.New("TLS Handshake failed: tls: failed to verify certificate: x509: x"), false)
	if e.Code != output.CodeConnectionFailed || !strings.Contains(e.Hint, "/TargetTrustServerCertificate:True") {
		t.Errorf("a certificate: %+v", e)
	}
}

func TestDiagnostics(t *testing.T) {
	t.Cleanup(func() { slog.SetDefault(slog.New(slog.DiscardHandler)) })
	file := filepath.Join(t.TempDir(), "d.log")
	run := func(args string) (log, stderr string) {
		t.Helper()
		if err := os.WriteFile(file, []byte("before\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, _, stderr = runMain(append([]string{"/a:Publish", "/sf:x", "/tsn:srv", "/tdn:shop", "/tu:u", "/tp:hunter2", "/v:Key=hunter2", "/df:" + file}, strings.Fields(args)...)...)
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b)+stderr, "hunter2") {
			t.Errorf("%s: a secret is shown:\n%s%s", args, b, stderr)
		}
		return string(b), stderr
	}
	log, stderr := run("")
	if !strings.HasPrefix(log, "before\n") || !strings.Contains(log, "name=TargetDatabaseName value=shop") ||
		!strings.Contains(log, "level=ERROR msg=failed code=USAGE_ERROR message=") || strings.Contains(stderr, "msg=") {
		t.Errorf("the log:\n%s\nstderr:\n%s", log, stderr)
	}
	if log, stderr = run("/d"); !strings.Contains(stderr, "msg=started") || !strings.Contains(log, "msg=started") {
		t.Errorf("both:\n%s\nstderr:\n%s", log, stderr)
	}
	for level, want := range map[string]int{"None": 11, "Information": 11, "Error": 1, "Critical": 0, "Off": 0} {
		if log, _ := run("/dl:" + level); strings.Count(log, "msg=") != want {
			t.Errorf("%s:\n%s", level, log)
		}
	}
	log, _ = run("/p:HashObjectNamesInLogs=True /ConfirmDatabase:shop")
	if strings.Contains(log, "shop") || strings.Contains(log, "srv") || strings.Contains(log, "message=") || !strings.Contains(log, "value=True") {
		t.Errorf("hashed:\n%s", log)
	}
	_, name, _ := strings.Cut(log, "name=TargetDatabaseName value=")
	if name = strings.Fields(name)[0]; strings.Count(log, name) != 2 {
		t.Errorf("one name has two hashes:\n%s", log)
	}
	if exit, _, stderr := runMain("/a:Publish", "/df:"+filepath.Join(file, "x")); exit != 2 || !strings.Contains(stderr, "/DiagnosticsFile: open") {
		t.Errorf("a file that cannot be: %d, %s", exit, stderr)
	}
}

func TestCallPanic(t *testing.T) {
	var b strings.Builder
	boom := func(context.Context, *Request) (*output.Result, error) { panic("boom") }
	if _, err := call(t.Context(), &Request{}, &b, boom); !strings.Contains(b.String(), "goroutine") || failure(err).Hint != "" {
		t.Errorf("with a log: %v\n%s", err, b.String())
	}
	if _, err := call(t.Context(), &Request{}, nil, boom); !strings.Contains(failure(err).Hint, "/Diagnostics:True") {
		t.Errorf("without a log: %+v", err)
	}
}

// TestOpen has the failures that need no server.
func TestOpen(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0") // it accepts, and never answers
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { silent.Close() }) // the subtests run after this function
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	for _, tc := range []struct {
		name   string
		addr   net.Addr
		cancel time.Duration
		want   output.Code
	}{
		{"closed", closed.Addr(), time.Minute, output.CodeConnectionFailed},
		{"silent", silent.Addr(), time.Minute, output.CodeTimeout},
		{"cancelled", silent.Addr(), 50 * time.Millisecond, output.CodeCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r, err := Read([]string{"/a:Export", "/ssn:" + strings.Replace(tc.addr.String(), ":", ",", 1), "/sdn:d", "/su:u", "/sp:hunter2", "/st:1"}, Env{})
			if err != nil {
				t.Fatal(err)
			}
			c, err := r.database("Source")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer time.AfterFunc(tc.cancel, cancel).Stop()
			start := time.Now()
			_, err = c.open(ctx)
			if err == nil {
				t.Fatal("it connected")
			}
			if e := failure(err); e.Code != tc.want || strings.Contains(e.Message, "hunter2") || time.Since(start) > 5*time.Second {
				t.Errorf("%v after %v", e, time.Since(start))
			}
		})
	}
}
