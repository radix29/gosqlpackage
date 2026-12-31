package cli

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/radix29/gosmo"
	"github.com/radix29/gosqlpackage/internal/output"
)

// The numbers of SQL Server's errors that have a code of their own. The text follows
// the language of the session, the number does not.
var (
	loginFailed = []int32{18456, 18452, 18470, 18486, 18487, 18488}
	// 4063 comes for a missing database when the server falls back to the default
	// one of the login, and the driver refuses that.
	cannotOpenDatabase = []int32{4060, 4063}
	lockTimeout        = []int32{1222}
)

func hasNumber(e *gosmo.SQLError, numbers []int32) bool {
	return slices.Contains(numbers, e.Number) ||
		slices.ContainsFunc(e.All, func(m gosmo.SQLError) bool { return slices.Contains(numbers, m.Number) })
}

// failure is what ended an action, with its code. An action gives an *output.Error
// for what it knows better.
func failure(err error) *output.Error {
	if e, ok := errors.AsType[*output.Error](err); ok {
		return e
	}
	text := err.Error()
	fail := func(code output.Code, hint string) *output.Error { return output.NewError(code, text, hint) }
	server, isServer := gosmo.AsSQLError(err)
	broken, isBroken := errors.AsType[*net.OpError](err)
	switch {
	case errors.Is(err, context.Canceled):
		return output.NewError(output.CodeCancelled, "cancelled", "")
	case errors.Is(err, context.DeadlineExceeded):
		return fail(output.CodeTimeout, "Raise /p:CommandTimeout= or /p:LongRunningCommandTimeout=; 0 waits without end.")
	case isServer && hasNumber(server, lockTimeout):
		return fail(output.CodeTimeout, "Another session holds a lock. Raise /p:DatabaseLockTimeout=; -1 waits without end.")
	case errors.Is(err, gosmo.ErrNotFound):
		return fail(output.CodeNotFound, "")
	case gosmo.IsPermissionDenied(err), errors.Is(err, gosmo.ErrDefinitionHidden): // which is an ErrUnsupported too
		return fail(output.CodePermissionDenied, "")
	case gosmo.IsMissingOrDenied(err):
		return fail(output.CodeNotFound, "The server does not say which: the object is missing, or the login may not see it.")
	case errors.Is(err, gosmo.ErrUnsupported), errors.Is(err, gosmo.ErrUnsupportedVersion):
		return fail(output.CodeUnsupported, "")
	case isServer:
		return fail(output.CodeSQLError, "")
	case isBroken && broken.Timeout():
		return fail(output.CodeTimeout, "")
	case isBroken, errors.Is(err, driver.ErrBadConn):
		// Not any net.Error: the one of a file is a syscall.Errno, which is one.
		return fail(output.CodeConnectionFailed, "")
	}
	return fail(output.CodeGeneralError, "")
}

// failure is why c did not connect.
func (c *connection) failure(err error, timedOut bool) *output.Error {
	text := strings.TrimPrefix(strings.TrimPrefix(err.Error(), "gosmo: "), "ping: ")
	fail := func(code output.Code, hint string) *output.Error { return output.NewError(code, text, hint) }
	if e, ok := gosmo.AsSQLError(err); ok {
		switch {
		case hasNumber(e, cannotOpenDatabase):
			return fail(output.CodeNotFound, "The database does not exist, or the login cannot open it.")
		case hasNumber(e, loginFailed):
			hint := "Check the login and its password."
			switch {
			case c.options.AccessToken != "":
				hint = "Check the access token: it may have expired, or be for another resource."
			case c.options.Auth == gosmo.AuthSQLServer && c.options.Password == "":
				hint = fmt.Sprintf("No password was given: use /%sPasswordEnv: or /%sPasswordStdin.", c.side, c.side)
			}
			return fail(output.CodeAuthFailed, hint)
		}
		return failure(err)
	}
	if _, ok := errors.AsType[*azidentity.AuthenticationFailedError](err); ok {
		return fail(output.CodeAuthFailed, "")
	}
	network, ok := errors.AsType[net.Error](err)
	if timedOut || errors.Is(err, context.DeadlineExceeded) || ok && network.Timeout() {
		return fail(output.CodeTimeout, fmt.Sprintf("The limit is %v: raise /%sTimeout:, or Connect Timeout in a connection string.", c.timeout, c.side))
	}
	if _, isTLS := strings.CutPrefix(text, "TLS Handshake failed"); c.options.Auth == gosmo.AuthWindows && !ok && !isTLS {
		// Neither the network nor the server: what gets the ticket.
		return fail(output.CodeAuthFailed, fmt.Sprintf("Without /%sUser: the sign-in is with Windows authentication; "+
			"other systems need Kerberos, and a ticket of kinit.", c.side))
	}
	hint := ""
	// The driver keeps only the text of this one. It is Go's, so always English.
	if strings.Contains(text, "certificate") && strings.Contains(text, "TLS Handshake failed") {
		hint = fmt.Sprintf("Connections are encrypted by default. If the server is the right one: "+
			"/%sTrustServerCertificate:True, or /%sHostNameInCertificate: for the name in its certificate.", c.side, c.side)
	}
	return fail(output.CodeConnectionFailed, hint)
}
