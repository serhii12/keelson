package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/serhii12/keelson/foundation/config"
	"github.com/serhii12/keelson/foundation/mcpclient"
)

// Exit codes. Scripts and agents branch on them.
const (
	exitOK       = 0
	exitFailure  = 1
	exitUsage    = 2
	exitNotReady = 3
)

// env is what one command run gets.
type env struct {
	ctx    context.Context //nolint:containedctx // one value per command run, never stored past it
	args   []string
	json   bool
	stdout io.Writer
	stderr io.Writer
	lookup func(string) (string, bool)
}

// command is one subcommand. flags registers the command's flags on fs
// and returns the function that runs it, so help reads the same flags.
type command struct {
	name    string
	args    string
	summary string
	// jsonInput means --json carries the input, and the output is always JSON.
	jsonInput bool
	flags     func(fs *flag.FlagSet) func(env) error
}

func commands() []command {
	return []command{
		{name: "serve", summary: "Run the API, sign-in, jobs and the web app. The default command.", flags: serveFlags},
		{name: "migrate", summary: "Apply pending migrations as the MIGRATE_DATABASE_URL owner role.", flags: migrateFlags},
		{name: "seed", summary: "Add the fakeidp user alice, her tenant and sample projects. Refused in production.", flags: seedFlags},
		{name: "doctor", summary: "Check the toolchain, database, migrations, config, identity provider, model, web app and ports.", flags: doctorFlags},
		{name: "routes", summary: "List every HTTP route with its access label, scope and action.", flags: routesFlags},
		{name: "actions", summary: "List the registry actions, or with --remote the tools that APP_TOKEN can call.", flags: actionsFlags},
		{name: "token", summary: "Print a dev access token for the MCP endpoint from the fake IdP. Refused unless APP_ENV is dev.", flags: tokenFlags},
		{name: "call", args: "<action>", summary: "Run one action on a running app over MCP with the APP_TOKEN bearer token.", jsonInput: true, flags: callFlags},
		{name: "openapi", summary: "Print the OpenAPI contract.", flags: openapiFlags},
		{name: "version", summary: "Print the commit SHA and the Go version of this binary.", flags: versionFlags},
		{name: "help", args: "[command]", summary: "List the commands, or the flags and settings of one command.", flags: helpFlags},
	}
}

// cliError is a failure with the stable code and hint that the HTTP
// problem body uses for the same failure.
type cliError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
	exit    int
}

func (e *cliError) Error() string { return e.Message }

func usageError(msg, hint string) *cliError {
	return &cliError{Code: "invalid_argument", Message: msg, Hint: hint, exit: exitUsage}
}

// cli runs one command and returns the exit code. Only serve, or no
// command at all, starts the server.
func cli(ctx context.Context, args []string, stdout, stderr io.Writer, lookup func(string) (string, bool)) int {
	name := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		name, args = args[0], args[1:]
	} else if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		name, args = "help", args[1:]
	}

	all := commands()
	i := slices.IndexFunc(all, func(c command) bool { return c.name == name })
	if i < 0 {
		jsonOut := slices.Contains(args, "--json")
		return report(stderr, jsonOut, usageError("unknown command "+name+".", "Run app help to list the commands."))
	}
	cmd := all[i]

	fs := flag.NewFlagSet(cmd.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var jsonOut bool
	if !cmd.jsonInput {
		fs.BoolVar(&jsonOut, "json", false, "print stable JSON instead of text")
	}
	run := cmd.flags(fs)
	pos, err := parseInterleaved(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		if herr := writeHelp(stdout, cmd.name, jsonOut); herr != nil {
			return report(stderr, jsonOut, herr)
		}
		return exitOK
	}
	if err != nil {
		return report(stderr, jsonOut || cmd.jsonInput, usageError(err.Error()+".", "Run app help "+cmd.name+" to list its flags."))
	}

	e := env{ctx: ctx, args: pos, json: jsonOut || cmd.jsonInput, stdout: stdout, stderr: stderr, lookup: lookup}
	if err := run(e); err != nil {
		return report(stderr, e.json, err)
	}
	return exitOK
}

// parseInterleaved accepts flags after positional arguments too, as in
// `app call delete_project --yes`.
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// report writes err to stderr and returns its exit code.
func report(stderr io.Writer, asJSON bool, err error) int {
	ce, ok := errors.AsType[*cliError](err)
	if !ok {
		ce = &cliError{Code: "internal", Message: err.Error(), Hint: "Read the message, fix the cause, then run the command again.", exit: exitFailure}
		if te, isTool := mcpclient.AsToolError(err); isTool {
			ce = &cliError{Code: te.Code, Message: te.Message, Hint: te.Hint, exit: exitFailure}
		}
	}
	text := "error: " + ce.Message + " (" + ce.Code + ")\nhint: " + ce.Hint + "\n"
	if asJSON {
		data, merr := json.Marshal(ce)
		if merr != nil {
			return exitFailure
		}
		text = string(data) + "\n"
	}
	if _, werr := io.WriteString(stderr, text); werr != nil {
		return exitFailure
	}
	if ce.exit == exitOK {
		return exitFailure
	}
	return ce.exit
}

// emit writes v as one JSON document, or the human text from text.
func emit[T any](e env, v T, text func(w io.Writer) error) error {
	if e.json {
		data, err := json.Marshal(v, json.Deterministic(true))
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(e.stdout, string(data))
		return err
	}
	return text(e.stdout)
}

func table(w io.Writer, header string, rows [][]string) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, header); err != nil {
		return err
	}
	for _, r := range rows {
		if _, err := fmt.Fprintln(tw, strings.Join(r, "\t")); err != nil {
			return err
		}
	}
	return tw.Flush()
}

func noArgs(e env) error {
	if len(e.args) > 0 {
		return usageError("unexpected argument "+e.args[0]+".", "Run app help to list the commands and their arguments.")
	}
	return nil
}

// helpDoc is the machine-readable catalog of commands, flags and settings.
type helpDoc struct {
	Commands  []helpCommand  `json:"commands"`
	Env       []config.Var   `json:"env"`
	ExitCodes map[string]int `json:"exit_codes"`
}

type helpCommand struct {
	Name    string     `json:"name"`
	Args    string     `json:"args,omitempty"`
	Summary string     `json:"summary"`
	Flags   []helpFlag `json:"flags"`
}

type helpFlag struct {
	Name    string `json:"name"`
	Usage   string `json:"usage"`
	Default string `json:"default"`
}

func catalog() helpDoc {
	doc := helpDoc{
		Env:       config.Vars(&Config{}),
		ExitCodes: map[string]int{"ok": exitOK, "failure": exitFailure, "usage": exitUsage, "not_ready": exitNotReady},
	}
	for _, c := range commands() {
		fs := flag.NewFlagSet(c.name, flag.ContinueOnError)
		if !c.jsonInput {
			fs.Bool("json", false, "print stable JSON instead of text")
		}
		c.flags(fs)
		hc := helpCommand{Name: c.name, Args: c.args, Summary: c.summary, Flags: []helpFlag{}}
		fs.VisitAll(func(f *flag.Flag) {
			hc.Flags = append(hc.Flags, helpFlag{Name: f.Name, Usage: f.Usage, Default: f.DefValue})
		})
		doc.Commands = append(doc.Commands, hc)
	}
	return doc
}

func helpFlags(*flag.FlagSet) func(env) error {
	return func(e env) error {
		name := ""
		if len(e.args) > 0 {
			name = e.args[0]
		}
		if len(e.args) > 1 {
			return usageError("help takes one command name.", "Run app help to list the commands.")
		}
		return writeHelp(e.stdout, name, e.json)
	}
}

// writeHelp prints the catalog, or one command with its flags. The text
// is generated from the command table, so it cannot drift from the code.
func writeHelp(w io.Writer, name string, asJSON bool) error {
	doc := catalog()
	if name != "" {
		i := slices.IndexFunc(doc.Commands, func(c helpCommand) bool { return c.Name == name })
		if i < 0 {
			return usageError("unknown command "+name+".", "Run app help to list the commands.")
		}
		doc.Commands = doc.Commands[i : i+1]
		if name != "serve" && name != "doctor" && name != "migrate" && name != "seed" {
			doc.Env = nil
		}
	}
	e := env{json: asJSON, stdout: w}
	return emit(e, doc, func(w io.Writer) error {
		var b strings.Builder
		if name == "" {
			b.WriteString("app is the service and its operator CLI. Nothing prompts.\n\nUsage: app <command> [flags]\n\nCommands:\n")
			for _, c := range doc.Commands {
				fmt.Fprintf(&b, "  %-9s %s\n", c.Name, c.Summary)
			}
			b.WriteString("\nRun app help <command> for its flags. Every command takes --json; call takes its input there and always prints JSON.\n")
			b.WriteString("Exit codes: 0 ok, 1 failure, 2 usage error, 3 not ready (doctor).\n")
			_, err := io.WriteString(w, b.String())
			return err
		}
		c := doc.Commands[0]
		fmt.Fprintf(&b, "Usage: app %s", c.Name)
		if c.Args != "" {
			b.WriteString(" " + c.Args)
		}
		b.WriteString(" [flags]\n\n" + c.Summary + "\n\nFlags:\n")
		for _, f := range c.Flags {
			fmt.Fprintf(&b, "  --%-16s %s", f.Name, f.Usage)
			if f.Default != "" && f.Default != "false" {
				b.WriteString(" (default " + f.Default + ")")
			}
			b.WriteString("\n")
		}
		if len(doc.Env) > 0 {
			usage, err := config.Usage(&Config{})
			if err != nil {
				return err
			}
			b.WriteString("\nSettings (environment variables):\n" + usage)
		}
		_, err := io.WriteString(w, b.String())
		return err
	})
}
