package cli

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/gokit/fileutil"
	"github.com/radix29/gosmo"
	"github.com/radix29/gosqlpackage/dac"
	"github.com/radix29/gosqlpackage/internal/output"
	"github.com/radix29/gosqlpackage/internal/version"
)

// driftReport is /Action:DriftReport: what changed in a database since it was registered. That there is something is no error.
func driftReport(ctx context.Context, r *Request) (*output.Result, error) {
	files, err := r.planFiles()
	if err != nil {
		return nil, err
	}
	conn, err := r.database("Target")
	if err != nil {
		return nil, err
	}
	s, err := conn.open(ctx)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	name := conn.options.Database
	registered, err := dac.ReadRegistration(ctx, s, name, r.timeouts.command)
	if err != nil {
		return nil, registrationError(err, nothingWritten)
	}
	now, err := dac.ReadTarget(ctx, s.DatabaseRef(name), r.timeouts.command)
	if err != nil {
		return nil, err
	}
	d, err := r.findDrift(ctx, s, registered, now)
	if err != nil {
		return nil, err
	}
	to, err := fileutil.CreateStream(files[0].path, 0o666)
	if err != nil {
		return nil, usage("", "/%s: %v", files[0].param, err)
	}
	defer to.Abort()
	if err := d.Report(to); err != nil {
		return nil, err
	}
	if err := to.Commit(); err != nil {
		return nil, fmt.Errorf("write /%s: %w", files[0].param, err)
	}
	res := &output.Result{}
	for _, f := range [][2]string{{"database", name}, {"name", registered.Metadata.Name}, {"version", registered.Metadata.Version}, {"drifted", strconv.FormatBool(d.IsDrifted())},
		{"additions", strconv.Itoa(len(d.Additions))}, {"removals", strconv.Itoa(len(d.Removals))}, {"modifications", strconv.Itoa(len(d.Modifications))}, {"report", files[0].path}} {
		res.Fields = append(res.Fields, output.Field{Key: f[0], Value: f[1]})
	}
	res.Sets = append(res.Sets, driftSet(d))
	if len(d.Others) > 0 {
		others := newSet("others", textual("change"), textual("type"), textual("object"))
		for _, c := range d.Others {
			e := c.Target
			if e == nil {
				e = c.Source
			}
			others.add(driftWord[c.Kind.String()], strings.TrimPrefix(e.Type, "Sql"), label(e))
		}
		res.Sets = append(res.Sets, others.done())
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d more differences are not in the report, as Microsoft's does not take them for drift: see others.", len(d.Others)))
	}
	if len(now.LeftOut) > 0 {
		res.Sets = append(res.Sets, refusedSet(now.LeftOut))
		res.Warnings = append(res.Warnings, fmt.Sprintf("%d objects or attributes of the database are not supported, and no drift of them is seen: see unsupported.", len(now.LeftOut)))
	}
	return res, nil
}

// driftWord is a change that would undo the drift, as the drift.
var driftWord = map[string]string{"Create": "Removal", "Drop": "Addition", "Alter": "Modification"}

func (r *Request) findDrift(ctx context.Context, s *gosmo.Server, registered *dac.Registration, now *dac.ReadResult) (*dac.Drift, error) {
	server := &limitedServer{db: s.DB(), limit: r.timeouts.command}
	defer server.release()
	start := time.Now()
	d, err := dac.FindDrift(ctx, registered.Model, now.Model, server)
	if err == nil {
		slog.Info("looked for drift", "drifted", d.IsDrifted(), "elapsed", time.Since(start))
	}
	return d, err
}

func driftSet(d *dac.Drift) output.Set {
	set := newSet("drift", textual("change"), textual("type"), textual("object"))
	for _, x := range []struct {
		change string
		items  []dac.DriftItem
	}{{"Addition", d.Additions}, {"Removal", d.Removals}, {"Modification", d.Modifications}} {
		for _, i := range x.items {
			typ, name := strings.TrimPrefix(i.Type, "Sql"), i.Name
			if i.Parent != "" && i.Type == "SqlFullTextIndex" || name == "" {
				name = "on " + i.Parent
			} else if i.Parent != "" {
				name = i.Parent + "." + i.Name
			}
			switch i.Kind {
			case dac.DriftPermission:
				typ, name = "PermissionStatement", fmt.Sprintf("%d on %s %s", i.Count, typ, name)
			case dac.DriftProperty:
				typ, name = "ExtendedProperty", fmt.Sprintf("%d on %s %s", i.Count, typ, name)
			}
			set.add(x.change, typ, name)
		}
	}
	return set.done()
}

// registrationError gives an error of the registration its code.
func registrationError(err error, nothing string) error {
	e := *failure(err)
	switch {
	case errors.Is(err, dac.ErrNotRegistered):
		e.Code, e.Hint = output.CodeNotFound, "Publish registers it with /p:RegisterDataTierApplication=True."
	case errors.Is(err, dac.ErrRegistrar):
		e.Code = output.CodePermissionDenied
	}
	e.Hint = strings.TrimSpace(e.Hint + " " + nothing)
	return &e
}

// beforeRegistering stops a Publish that is to register the database: when the login may not, and when the database has drifted from an
// older registration. Only such a Publish looks, as with Microsoft's.
func (d *deployment) beforeRegistering(ctx context.Context, r *Request, res *output.Result) error {
	name := d.script.Database
	if err := dac.MayRegister(ctx, d.server, name, d.script.Create, r.timeouts.command); err != nil {
		return registrationError(err, nothingChanged)
	}
	if d.script.Create || r.property("BlockWhenDriftDetected") != "True" {
		return nil
	}
	registered, err := dac.ReadRegistration(ctx, d.server, name, r.timeouts.command)
	if errors.Is(err, dac.ErrNotRegistered) {
		return nil
	}
	if err != nil {
		return registrationError(err, nothingChanged)
	}
	drift, err := r.findDrift(ctx, d.server, registered, &d.target)
	if err != nil || !drift.IsDrifted() {
		return err
	}
	res.Sets = append(res.Sets, driftSet(drift))
	return output.NewError(output.CodeBlocked, "the database has drifted from its registered data-tier application",
		"The set drift says how. /p:BlockWhenDriftDetected=False publishes all the same. "+nothingChanged)
}

// register registers the database as it is after a Publish.
func (d *deployment) register(ctx context.Context, r *Request, res *output.Result) error {
	notes, err := dac.Register(ctx, d.server, d.script.Database, dac.RegisterOptions{Metadata: d.metadata, ProductName: "gosqlpackage", ProductVersion: version.Version,
		CommandTimeout: r.timeouts.command})
	res.Warnings = append(res.Warnings, notes...)
	res.Fields = append(res.Fields, output.Field{Key: "registered", Value: strconv.FormatBool(err == nil)})
	if err != nil {
		return registrationError(err, "The changes are made; only the registration is not.")
	}
	return nil
}
