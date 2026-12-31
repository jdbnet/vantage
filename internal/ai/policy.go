// Package ai lets an AI model work on a server over an open SSH session, with
// every command checked here and, unless the user says otherwise, approved.
package ai

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"mvdan.cc/sh/v3/syntax"
)

// Level is how careful Vantage has to be with something.
type Level int

const (
	// ReadOnly only looks. It may run unasked in auto read-only and YOLO modes.
	ReadOnly Level = iota
	// Change may alter the system. It runs unasked only in YOLO mode.
	Change
	// Dangerous can destroy data, lock the user out or expose a secret. It is
	// approved by hand in every mode.
	Dangerous
)

func (l Level) String() string { return [...]string{"read-only", "change", "dangerous"}[l] }

// Verdict is the policy's view of a command or file, with the reasons for
// anything above ReadOnly.
type Verdict struct {
	Level   Level
	Reasons []string
	// Overwrites are the files the command would replace. Whether that loses
	// anything depends on what is on the server.
	Overwrites []overwrite
	// Moves is set when the command changes folder, so relative names are not
	// relative to where it started.
	Moves bool
}

// overwrite is a destination and, when copying or moving, what goes into it.
type overwrite struct {
	dest    word
	sources []string
}

func (v *Verdict) raise(l Level, reason string) {
	if l > v.Level {
		v.Level, v.Reasons = l, nil
	}
	if l == v.Level && l > ReadOnly && !slices.Contains(v.Reasons, reason) {
		v.Reasons = append(v.Reasons, reason)
	}
}

// Classify judges a shell command. Every command in it counts, including those
// inside pipes, substitutions, wrappers such as sudo and sh -c. It is a safety
// net over a language that cannot be fully analysed: what it cannot read it
// calls dangerous, but a program it does not know is only a Change.
func Classify(command string) Verdict {
	var v Verdict
	if strings.ContainsFunc(command, deceptive) {
		v.raise(Dangerous, "contains hidden characters that can disguise what it does")
	}
	if containsMask(command) {
		v.raise(Dangerous, "contains a masked secret or left-out text, which would be written literally")
	}
	classify(command, &v, 0)
	return v
}

// deceptive reports characters that change how a command looks on screen.
func deceptive(r rune) bool {
	return r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r))
}

// classify reads the command both ways, because the server's sh may be a POSIX
// shell or bash, and they disagree about things such as &>. The stricter
// reading wins.
func classify(src string, v *Verdict, depth int) {
	if depth > 4 {
		v.raise(Dangerous, "nested too deeply to check")
		return
	}
	for _, variant := range []syntax.LangVariant{syntax.LangPOSIX, syntax.LangBash} {
		file, err := syntax.NewParser(syntax.Variant(variant)).Parse(strings.NewReader(src), "")
		if err != nil {
			v.raise(Dangerous, "cannot be parsed, so it cannot be checked")
			continue
		}
		classifyFile(file, v, depth)
	}
}

// harmlessVars only change how output looks.
var harmlessVars = map[string]bool{"LANG": true, "LANGUAGE": true, "TZ": true, "COLUMNS": true, "LINES": true, "TERM": true}

// runsCode matches variables whose value a program may run or load.
var runsCode = regexp.MustCompile(`^(PATH|LD_.*|DYLD_.*|GIT_.*|.*PAGER|LESS.*|EDITOR|VISUAL|BASH_ENV|ENV|IFS|SHELLOPTS|BASHOPTS|PROMPT_COMMAND|PS4|SUDO_ASKPASS|.*_COMMAND|.*_OPTS|.*OPTIONS|PERL5.*|PYTHON.*|RUBY.*)$`)

func classifyFile(file *syntax.File, v *Verdict, depth int) {
	entersSystem := false
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.CallExpr:
			for _, a := range n.Assigns {
				if a.Name == nil {
					continue
				}
				switch name := a.Name.Value; {
				case harmlessVars[name] || strings.HasPrefix(name, "LC_"):
				case runsCode.MatchString(name):
					v.raise(Dangerous, "sets "+name+", which can change what programs run")
				default:
					v.raise(Change, "sets a variable")
				}
			}
			if len(n.Args) == 0 {
				return true
			}
			args := make([]word, len(n.Args))
			for i, w := range n.Args {
				args[i] = literal(w)
			}
			v.Moves = v.Moves || args[0].text == "cd" || args[0].text == "pushd"
			if args[0].text == "cd" && len(args) > 1 && systemPath(path.Clean(args[1].text)+"/x") {
				entersSystem = true
			}
			classifyCall(args, v, depth)
		case *syntax.Redirect:
			classifyRedirect(n, v)
		case *syntax.FuncDecl:
			v.raise(Change, "defines a shell function")
			if n.Name != nil && n.Name.Value == ":" {
				v.raise(Dangerous, "looks like a fork bomb")
			}
		case *syntax.DeclClause, *syntax.CoprocClause, *syntax.ArithmCmd, *syntax.LetClause:
			v.raise(Change, "changes the shell")
		}
		return true
	})
	// Relative names mean system files from there.
	if entersSystem && v.Level == Change {
		v.raise(Dangerous, "changes files from inside a system folder")
	}
}

// word is an argument, and whether its value is known before the command runs.
// glob means the shell may expand it into file names.
type word struct {
	text  string
	known bool
	glob  bool
}

// braces matches text the shell expands into several words.
var braces = regexp.MustCompile(`\{[^{}]*(,|\.\.)[^{}]*\}`)

func literal(w *syntax.Word) word {
	var b strings.Builder
	known, glob := true, false
	var walk func(parts []syntax.WordPart, quoted bool)
	walk = func(parts []syntax.WordPart, quoted bool) {
		for _, p := range parts {
			switch x := p.(type) {
			case *syntax.Lit:
				if !quoted {
					glob = glob || strings.ContainsAny(x.Value, "*?[")
					known = known && !braces.MatchString(x.Value)
				}
				b.WriteString(strings.ReplaceAll(x.Value, `\`, ""))
			case *syntax.SglQuoted:
				// $'..' has escapes that are not worked out here.
				known = known && !(x.Dollar && strings.Contains(x.Value, `\`))
				b.WriteString(x.Value)
			case *syntax.DblQuoted:
				walk(x.Parts, true)
			default:
				known = false
				b.WriteString("$?")
			}
		}
	}
	walk(w.Parts, false)
	return word{b.String(), known, glob}
}

func classifyRedirect(r *syntax.Redirect, v *Verdict) {
	if r.Word == nil {
		return
	}
	target := literal(r.Word)
	if strings.HasPrefix(target.text, "/dev/tcp/") || strings.HasPrefix(target.text, "/dev/udp/") {
		v.raise(Dangerous, "opens a network connection")
		return
	}
	switch r.Op {
	case syntax.RdrIn:
		if !target.known {
			v.raise(Change, "reads a file that is only known when it runs")
		}
		if secretPath(target.text) || target.glob && secretGlob(target.text) {
			v.raise(Dangerous, "reads a file that holds secrets")
		}
		return
	case syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc, syntax.DplIn:
		return
	case syntax.DplOut:
		if target.text == "-" || strings.Trim(target.text, "0123456789") == "" {
			return
		}
	}
	if slices.Contains([]string{"/dev/null", "/dev/stdout", "/dev/stderr"}, target.text) {
		return
	}
	if r.Op != syntax.AppOut && r.Op != syntax.AppAll {
		v.Overwrites = append(v.Overwrites, overwrite{dest: target})
	}
	switch {
	case !target.known || target.glob:
		v.raise(Dangerous, "writes to a file that is only known when it runs")
	case r.Op == syntax.AppOut || r.Op == syntax.AppAll:
		if protectedWrite(target.text) {
			v.raise(Dangerous, "appends to a file that can lock you out or break the system")
		} else {
			v.raise(Change, "writes to a file")
		}
	case systemPath(target.text):
		v.raise(Dangerous, "overwrites a system file or device")
	default:
		v.raise(Change, "writes to a file")
	}
}

var secretNames = []string{"shadow", "shadow-", "gshadow", "id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", ".env", ".netrc", ".pgpass", ".my.cnf", "credentials", "session.key", "dek", "master.key", "kubeconfig", ".bash_history", ".zsh_history", ".git-credentials"}

func secretPath(p string) bool {
	base := path.Base(p)
	return slices.Contains(secretNames, base) || strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") ||
		strings.HasPrefix(base, ".env.") || strings.Contains(p, "/etc/ssl/private") || strings.Contains(p, "/proc/") && base == "environ" ||
		strings.Contains(p, ".gnupg/") || strings.HasSuffix(p, ".kube/config") || strings.HasSuffix(p, ".docker/config.json") ||
		(strings.Contains(p, ".ssh/") && !strings.HasSuffix(base, ".pub") && base != "known_hosts" && base != "config" && base != "authorized_keys")
}

// secretGlob reports a pattern, such as /etc/sha*, that would take in a file
// holding secrets.
func secretGlob(p string) bool {
	base := path.Base(p)
	if strings.Contains(p, ".ssh/") || strings.Contains(p, ".gnupg/") {
		return true
	}
	// A bare * says nothing about what the user is after.
	if len(strings.Trim(base, "*?.")) < 2 {
		return false
	}
	return slices.ContainsFunc(secretNames, func(name string) bool {
		ok, err := path.Match(base, name)
		return ok && err == nil
	})
}

// protectedWrite names files where a bad change can lock the user out, stop the
// machine booting or have something run later, so it is always approved by hand.
func protectedWrite(p string) bool {
	p = path.Clean(p)
	base := path.Base(p)
	if slices.Contains([]string{"authorized_keys", ".bashrc", ".bash_profile", ".bash_login", ".profile", ".zshrc", ".zprofile", ".zshenv", "crontab"}, base) || strings.Contains(p, ".ssh/") || strings.Contains(p, ".config/fish/") {
		return true
	}
	if slices.Contains([]string{"/etc/passwd", "/etc/shadow", "/etc/group", "/etc/sudoers", "/etc/fstab", "/etc/crypttab", "/etc/ssh/sshd_config", "/etc/environment", "/etc/profile", "/etc/nsswitch.conf", "/etc/hosts.allow", "/etc/hosts.deny", "/etc/rc.local"}, p) {
		return true
	}
	return slices.ContainsFunc([]string{"/boot/", "/dev/", "/proc/", "/sys/", "/etc/sudoers.d/", "/etc/ssh/", "/etc/pam.d/", "/etc/cron", "/var/spool/cron", "/etc/systemd/", "/etc/profile.d/", "/etc/ld.so", "/etc/init.d/", "/etc/network/", "/etc/netplan/"},
		func(prefix string) bool { return strings.HasPrefix(p, prefix) })
}

func systemPath(p string) bool {
	if protectedWrite(p) {
		return true
	}
	p = path.Clean(p)
	for _, root := range []string{"/etc/", "/usr/", "/bin/", "/sbin/", "/lib/", "/lib64/", "/var/lib/"} {
		if strings.HasPrefix(p, root) {
			return true
		}
	}
	return false
}
