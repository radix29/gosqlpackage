package cli

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/radix29/gosqlpackage/internal/output"
	"github.com/radix29/gosqlpackage/internal/version"
)

// diagnostics is the log that /Diagnostics and /DiagnosticsFile ask for: slog's
// default one, so that what a library writes with log.Printf is in it too, and
// nowhere when nobody asks.
type diagnostics struct {
	w    io.Writer // nil when there is no log
	file *os.File
	hash bool
}

// objectName is a name in the log, of a server or of anything in a database, which
// /p:HashObjectNamesInLogs hides. No name goes into the text of a log line.
type objectName string

// logLevels is /DiagnosticsLevel. None is everything, as with Microsoft's tool: only
// Off turns the log off.
var logLevels = map[string]slog.Level{
	"": slog.LevelDebug, "None": slog.LevelDebug, "Verbose": slog.LevelDebug, "Information": slog.LevelInfo,
	"Warning": slog.LevelWarn, "Error": slog.LevelError, "Critical": slog.LevelError + 4, "Off": slog.LevelError + 8,
}

func (r *Request) startLog(stderr io.Writer) (*diagnostics, error) {
	d := &diagnostics{hash: r.property("HashObjectNamesInLogs") == "True"}
	if r.Diagnostics() {
		d.w = stderr
	}
	if name := r.values[paramLogFile]; name != "" {
		f, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o666)
		if err != nil {
			return nil, usage("", "/%s: %v", paramLogFile, err)
		}
		d.file = f
		if d.w = f; r.Diagnostics() {
			d.w = io.MultiWriter(stderr, f)
		}
	}
	if d.w == nil {
		slog.SetDefault(slog.New(slog.DiscardHandler))
		return d, nil
	}
	key := make([]byte, 32)
	rand.Read(key)
	slog.SetDefault(slog.New(slog.NewTextHandler(d.w, &slog.HandlerOptions{
		Level: logLevels[r.values[paramLogLevel]],
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if name, ok := a.Value.Any().(objectName); ok {
				a.Value = slog.StringValue(d.name(string(name), key))
			}
			return a
		},
	})))
	slog.Info("started", "version", version.Version, "action", r.Action.String())
	for _, name := range r.seen {
		var v any = r.values[name]
		switch p := findParameter(name); {
		case p.secret:
			v = "[masked]"
		case p.kind == text: // a path has the name of a database often enough
			v = objectName(r.values[name])
		}
		slog.Info("parameter", "name", name, "value", v)
	}
	for _, s := range r.Properties {
		var v any = s.Value
		if p := findProperty(r.Action, s.Name); p.kind == text {
			v = objectName(s.Value)
		}
		slog.Info("property", "name", s.Name, "value", v)
	}
	for _, s := range r.Variables { // a value can be a password
		slog.Info("variable", "name", objectName(s.Name))
	}
	return d, nil
}

// name is a name as the log has it. The hash has a key of its own in each run, since
// one without could be looked up: names are easy to guess.
func (d *diagnostics) name(s string, key []byte) string {
	if !d.hash || s == "" {
		return s
	}
	h := hmac.New(sha256.New, key)
	io.WriteString(h, strings.ToLower(s))
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// failed logs an error. Its text can have names in it, the server's above all.
func (d *diagnostics) failed(e *output.Error) {
	if d.hash {
		slog.Error("failed", "code", e.Code)
		return
	}
	slog.Error("failed", "code", e.Code, "message", e.Message)
}

func (d *diagnostics) close() {
	if d.file != nil {
		d.file.Close()
	}
}
