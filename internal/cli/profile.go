package cli

import (
	"encoding/xml"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/radix29/gokit/textenc"
	"github.com/radix29/gosqlpackage/dac"
)

// profile is a publish profile: an MSBuild project whose elements are properties of Publish.
type profile struct {
	properties       []Setting // as in the file, but for those that are not one of a property
	variables        []Setting
	database, target string // TargetDatabaseName, TargetConnectionString
}

// notInProfile is the properties that Microsoft's takes from the command line only: in a profile it does not even look at their values.
var notInProfile = []string{"CommandTimeout", "LongRunningCommandTimeout", "DatabaseLockTimeout", "HashObjectNamesInLogs", "Storage", "ExcludeObjectType", "ExcludeObjectTypes",
	"DoNotDropObjectType", "DoNotDropObjectTypes"}

// ofVisualStudio is what a profile has for Visual Studio alone.
var ofVisualStudio = []string{"DeployScriptFileName", "ProfileVersionNumber"}

func readProfile(text string) (*profile, error) {
	var file struct {
		XMLName xml.Name
		Groups  []struct {
			Properties []struct {
				XMLName xml.Name
				Value   string `xml:",chardata"`
			} `xml:",any"`
		} `xml:"PropertyGroup"`
		Items []struct {
			Variables []struct {
				Include string  `xml:"Include,attr"`
				Value   *string `xml:"Value"`
			} `xml:"SqlCmdVariable"`
		} `xml:"ItemGroup"`
	}
	d := xml.NewDecoder(strings.NewReader(text))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil } // it is decoded already
	if err := d.Decode(&file); err != nil {
		return nil, err
	}
	if file.XMLName.Local != "Project" {
		return nil, fmt.Errorf("it is a %s, not a Project", file.XMLName.Local)
	}
	p := &profile{}
	for _, g := range file.Groups {
		for _, x := range g.Properties {
			value := strings.TrimSpace(x.Value)
			switch {
			case value == "":
			case strings.EqualFold(x.XMLName.Local, "TargetDatabaseName"):
				p.database = value
			case strings.EqualFold(x.XMLName.Local, "TargetConnectionString"):
				p.target = value
			default:
				p.properties = append(p.properties, Setting{x.XMLName.Local, value})
			}
		}
	}
	for _, g := range file.Items {
		for _, v := range g.Variables {
			if v.Include == "" || v.Value == nil { // one with a DefaultValue alone has none, as with Microsoft's
				continue
			}
			p.variables = append(p.variables, Setting{v.Include, *v.Value})
		}
	}
	return p, nil
}

// readProfile adds what /Profile: has to r. The command line wins.
func (r *Request) readProfile(env Env) error {
	name := r.values["Profile"]
	if name == "" || findParameter("Profile").actions&r.Action == 0 { // which check refuses
		return nil
	}
	fail := func(format string, a ...any) error {
		return usage("", "/Profile:%s: %s", name, fmt.Sprintf(format, a...))
	}
	if env.ReadFile == nil {
		return fail("not available here")
	}
	b, err := env.ReadFile(name)
	if err != nil {
		return usage("", "/Profile: %v", err)
	}
	text, _, lossy := textenc.Decode(b)
	if lossy {
		return fail("its text cannot be decoded")
	}
	p, err := readProfile(text)
	if err != nil {
		return fail("%v", err)
	}
	given := slices.Clone(r.Properties)
	has := func(name string) bool {
		return slices.ContainsFunc(given, func(s Setting) bool { return strings.EqualFold(s.Name, name) })
	}
	warn := func(format string, a ...any) {
		r.Warnings = append(r.Warnings, fmt.Sprintf("The profile "+format, a...))
	}
	in := func(names []string, name string) bool {
		return slices.ContainsFunc(names, func(x string) bool { return strings.EqualFold(x, name) })
	}
	types := map[string][]string{}
	seen := map[string]bool{}
	for _, s := range p.properties {
		q := findProperty(r.Action, s.Name)
		if seen[strings.ToLower(s.Name)] {
			return fail("%s is there twice", s.Name)
		}
		seen[strings.ToLower(s.Name)] = true
		switch {
		case in(ofVisualStudio, s.Name):
		case in(notInProfile, s.Name):
			warn("has %s, which only counts on the command line.", s.Name)
		case q == nil:
			// <ExcludeTables>True</ExcludeTables> is /p:ExcludeObjectType=Tables.
			option, typ := "", ""
			for _, prefix := range [][2]string{{"Exclude", "ExcludeObjectType"}, {"DoNotDrop", "DoNotDropObjectType"}} {
				if len(s.Name) > len(prefix[0]) && strings.EqualFold(s.Name[:len(prefix[0])], prefix[0]) && dac.IsObjectType(s.Name[len(prefix[0]):]) {
					option, typ = prefix[1], s.Name[len(prefix[0]):]
				}
			}
			if option == "" {
				warn("has %s, which is not known and has no effect.", s.Name)
				continue
			}
			v, ok := boolean.parse(s.Value, nil)
			if !ok {
				return fail("%s has the value %q; it is True or False", s.Name, s.Value)
			}
			if v == "True" {
				types[option] = append(types[option], typ)
			}
		case q.name == "IncludeCompositeObjects":
			// Visual Studio writes it into each. It is for packages that name others, which is not supported anyway.
			if !strings.EqualFold(s.Value, "False") && !has(q.name) {
				warn("has IncludeCompositeObjects, which has no effect here.")
			}
		case has(q.name):
		default:
			if _, ok := q.kind.parse(s.Value, q.values); !ok {
				return usage("It is "+q.kind.want(q.values)+".", "/Profile:%s: %s has the value %q", name, q.name, s.Value)
			}
			r.Properties = append(r.Properties, s)
		}
	}
	for _, option := range []string{"ExcludeObjectType", "DoNotDropObjectType"} {
		if has(option) || has(option+"s") {
			continue
		}
		for _, typ := range types[option] {
			r.Properties = append(r.Properties, Setting{option, typ})
		}
	}
	for _, v := range p.variables {
		if !slices.ContainsFunc(r.Variables, func(x Setting) bool { return strings.EqualFold(x.Name, v.Name) }) {
			r.Variables = append(r.Variables, v)
		}
	}

	r.profileDatabase = p.database
	if p.target == "" {
		return nil
	}
	if r.values["TargetFile"] != "" {
		warn("has a target server, which has no effect with /TargetFile.")
	} else if r.values["TargetServerName"] == "" && r.values["TargetConnectionString"] == "" {
		r.profileTarget = p.target
	}
	return nil
}
