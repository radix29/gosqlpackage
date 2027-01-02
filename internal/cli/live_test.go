//go:build livedb

package cli

// Run on every version:
//
//	go test -tags livedb ./internal/cli -run TestLive -livedb '<dsn>'

import (
	"context"
	"database/sql"
	"flag"
	"net/url"
	"strings"
	"testing"
	"time"

	_ "github.com/microsoft/go-mssqldb"
	"github.com/radix29/gosqlpackage/internal/output"
)

var liveDSN = flag.String("livedb", "", "SQL Server DSN for the live tests")

// liveDatabase drops a database of that name, now and after the test. run runs a batch as the administrator, and side is the parameters for the
// database as the source (s) or the target (t).
func liveDatabase(t *testing.T, name string) (db *sql.DB, run func(context.Context, string), side func(string) []string) {
	t.Helper()
	if *liveDSN == "" {
		t.Skip("no -livedb DSN given")
	}
	u, err := url.Parse(*liveDSN)
	if err != nil {
		t.Fatal("parse -livedb DSN")
	}
	if db, err = sql.Open("sqlserver", *liveDSN); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	run = func(ctx context.Context, q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	drop := "IF DB_ID('" + name + "') IS NOT NULL BEGIN ALTER DATABASE " + name + " SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE " + name + "; END"
	run(t.Context(), drop)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		run(ctx, drop)
	})
	host := u.Hostname()
	if port := u.Port(); port != "" {
		host += "," + port
	} else if u.Path != "" {
		host += `\` + strings.TrimPrefix(u.Path, "/")
	}
	password, _ := u.User.Password()
	return db, run, func(s string) []string {
		return []string{"/" + s + "sn:" + host, "/" + s + "dn:" + name, "/" + s + "u:" + u.User.Username(), "/" + s + "p:" + password, "/" + s + "tsc:True"}
	}
}

// TestLiveConnect connects with command lines, and has the server refuse some.
func TestLiveConnect(t *testing.T) {
	if *liveDSN == "" {
		t.Skip("no -livedb DSN given")
	}
	u, err := url.Parse(*liveDSN)
	if err != nil {
		t.Fatal("parse -livedb DSN")
	}
	admin, err := sql.Open("sqlserver", *liveDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	run := func(ctx context.Context, q string) {
		t.Helper()
		if _, err := admin.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const name, password = "gsp_cli_connect", "Gsp;'Conn-26"
	drop := `IF DB_ID('` + name + `') IS NOT NULL BEGIN ALTER DATABASE ` + name + ` SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE ` + name + `; END
IF SUSER_ID('` + name + `') IS NOT NULL DROP LOGIN ` + name
	run(t.Context(), drop)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		run(ctx, drop)
	})
	run(t.Context(), "CREATE DATABASE "+name)
	run(t.Context(), "CREATE TABLE "+name+".dbo.t (a int); INSERT "+name+".dbo.t VALUES (1)")
	run(t.Context(), "CREATE LOGIN "+name+" WITH PASSWORD = '"+strings.ReplaceAll(password, "'", "''")+"', CHECK_POLICY = OFF")

	host := u.Hostname()
	if port := u.Port(); port != "" {
		host += "," + port
	} else if u.Path != "" {
		host += `\` + strings.TrimPrefix(u.Path, "/")
	}
	sa, _ := u.User.Password()
	full := []string{"/ssn:" + host, "/su:" + u.User.Username(), "/sp:" + sa, "/stsc:True"}
	open := func(t *testing.T, args ...string) (*Request, *sql.DB, error) {
		t.Helper()
		r, err := Read(append([]string{"/a:Export"}, args...), Env{})
		if err != nil {
			t.Fatal(err)
		}
		c, err := r.database("Source")
		if err != nil {
			t.Fatal(err)
		}
		s, err := c.open(t.Context())
		if err != nil {
			return r, nil, err
		}
		t.Cleanup(func() { s.Close() })
		return r, s.DB(), nil
	}
	quoted := `"` + password + `"`

	for _, tc := range []struct {
		name string
		args []string
		code output.Code
	}{
		{"no database", append([]string{"/sdn:gsp_no_such"}, full...), output.CodeNotFound},
		{"wrong password", []string{"/ssn:" + host, "/sdn:master", "/su:" + name, "/sp:no", "/stsc:True"}, output.CodeAuthFailed},
		{"no password", []string{"/ssn:" + host, "/sdn:master", "/su:" + name, "/stsc:True"}, output.CodeAuthFailed},
		{"access token", []string{"/ssn:" + host, "/sdn:master", "/at:abc", "/stsc:True"}, output.CodeAuthFailed},
		{"certificate", append([]string{"/sdn:master"}, full[:3]...), output.CodeConnectionFailed},
		{"closed port", append([]string{"/ssn:127.0.0.1,9", "/sdn:master"}, full[1:]...), output.CodeConnectionFailed},
		{"no such host", append([]string{"/ssn:gsp-no-such-host.invalid", "/sdn:master"}, full[1:]...), output.CodeConnectionFailed},
		// Of TEST-NET-1, which nobody answers for.
		{"silent host", append([]string{"/ssn:192.0.2.1", "/sdn:master", "/st:1"}, full[1:]...), output.CodeTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := open(t, tc.args...)
			if err == nil {
				t.Fatal("it connected")
			}
			e := failure(err)
			t.Logf("%s | %s", e.Message, e.Hint)
			if e.Code != tc.code || strings.Contains(e.Message, sa) {
				t.Errorf("%s, want %s", e.Code, tc.code)
			}
		})
	}

	t.Run("session", func(t *testing.T) {
		_, db, err := open(t, "/scs:Data Source="+host+";Initial Catalog="+name+";User ID="+u.User.Username()+";Password='"+sa+
			"';TrustServerCertificate=yes;App=gsp test;WSID=here", "/p:DatabaseLockTimeout=7")
		if err != nil {
			t.Fatal(err)
		}
		// Twice: the second time the connection comes from the pool, reset.
		for range 2 {
			var database, app, host, encrypted string
			var lock int
			if err := db.QueryRowContext(t.Context(), `SELECT DB_NAME(), APP_NAME(), HOST_NAME(), @@LOCK_TIMEOUT,
(SELECT encrypt_option FROM sys.dm_exec_connections WHERE session_id = @@SPID)`).Scan(&database, &app, &host, &lock, &encrypted); err != nil {
				t.Fatal(err)
			}
			if database != name || app != "gsp test" || host != "here" || lock != 7000 || encrypted != "TRUE" {
				t.Errorf("%s %s %s %d %s", database, app, host, lock, encrypted)
			}
		}
	})
	t.Run("timeouts", func(t *testing.T) {
		r, db, err := open(t, append([]string{"/sdn:" + name, "/p:DatabaseLockTimeout=1", "/p:CommandTimeout=1"}, full...)...)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := withLimit(t.Context(), r.timeouts.command)
		defer cancel()
		_, err = db.ExecContext(ctx, "WAITFOR DELAY '00:00:20'")
		if err == nil || failure(err).Code != output.CodeTimeout {
			t.Errorf("a statement: %v", err)
		}
		tx, err := admin.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(t.Context(), "UPDATE "+name+".dbo.t SET a = 2"); err != nil {
			t.Fatal(err)
		}
		_, err = db.ExecContext(t.Context(), "UPDATE dbo.t SET a = 3")
		if err == nil || failure(err).Code != output.CodeTimeout {
			t.Errorf("a lock: %v", err)
		}
	})
	t.Run("rights", func(t *testing.T) {
		// A password with a semicolon and a quote, and a login that may do nothing.
		_, db, err := open(t, "/scs:Server="+host+";Database=master;UID="+name+";PWD="+quoted+";Trust Server Certificate=true")
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.ExecContext(t.Context(), "CREATE DATABASE gsp_cli_denied")
		if err == nil || failure(err).Code != output.CodePermissionDenied {
			t.Errorf("without the right: %v", err)
		}
		_, _, err = open(t, "/scs:Server="+host+";Database="+name+";UID="+name+";PWD="+quoted+";Trust Server Certificate=true")
		if err == nil || failure(err).Code != output.CodeNotFound {
			t.Errorf("a database it cannot open: %v", err)
		}
		_, err = db.ExecContext(t.Context(), "SELECT * FROM "+name+".dbo.t")
		if err == nil || failure(err).Code != output.CodePermissionDenied {
			t.Errorf("another database: %v", err)
		}
	})
}
