package ai

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// readers only look, whatever their arguments, short of a redirect.
var readers = set(`cat ls grep egrep fgrep zgrep zcat head tail wc cut tr nl tac rev column paste join comm diff cmp
	md5sum sha1sum sha256sum sha512sum od hexdump strings stat du df free uptime uname whoami id groups who w last lastlog
	ps pgrep pstree nproc lscpu lsblk lsusb lspci lsmod lsmem lsns lsof findmnt netstat vmstat iostat mpstat pwd echo
	true false sleep cd basename dirname readlink realpath which whereis type lsb_release getent printenv locale
	getfacl lsattr namei seq expr jq`)

// plainText readers are still harmless when an argument is only known later.
var plainText = set(`echo pwd true false sleep cd expr seq basename dirname`)

// destroyers are approved by hand whatever their arguments.
var destroyers = map[string]string{}

func init() {
	for reason, names := range map[string]string{
		"deletes files":                                            "rm rmdir unlink shred srm del erase rd remove-item",
		"can destroy data on a disk":                               "dd truncate wipefs fdisk sfdisk cfdisk sgdisk gdisk parted cryptsetup mdadm mkswap blkdiscard badblocks format diskpart pvremove vgremove lvremove lvreduce pvmove resize2fs",
		"shuts down or restarts the server":                        "shutdown reboot poweroff halt init telinit",
		"ends running processes":                                   "kill pkill killall skill",
		"changes users or passwords":                               "su passwd chpasswd visudo userdel deluser groupdel delgroup usermod",
		"runs commands that cannot be checked":                     "eval source . at batch chroot nsenter unshare alias trap hash enable",
		"runs another command, which cannot be checked":            "systemd-run flock taskset chrt runuser setpriv pkexec strace ltrace script parallel unbuffer expect make",
		"can open a connection or run commands":                    "nc ncat netcat socat telnet",
		"is an editor, which can run commands and change any file": "vi vim nvim ex ed view vimdiff nano emacs pico",
		"drops a database":                                         "dropdb dropuser",
	} {
		for _, name := range strings.Fields(names) {
			destroyers[name] = reason
		}
	}
}

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, f := range strings.Fields(s) {
		m[f] = true
	}
	return m
}

// interpreter matches languages, including versioned names such as python3.12.
var interpreter = regexp.MustCompile(`^(python|perl|ruby|node|nodejs|php|lua|tclsh|deno|bun|pwsh|awk|gawk|mawk|nawk)[0-9.]*$`)

var binDirs = []string{"/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/local/bin", "/usr/local/sbin"}

var sqlDestroys = regexp.MustCompile(`(?i)\b(drop|truncate)\s|\bdelete\s+from\b|\bflush(all|db)\b`)

// classifyCall judges one program and its arguments.
func classifyCall(args []word, v *Verdict, depth int) {
	if depth > 6 {
		v.raise(Dangerous, "nested too deeply to check")
		return
	}
	if !args[0].known || args[0].glob && args[0].text != "[" && args[0].text != "[[" {
		v.raise(Dangerous, "the program run is only known when it runs")
		return
	}
	name := path.Base(args[0].text)
	if strings.Contains(args[0].text, "/") && !slices.Contains(binDirs, path.Dir(args[0].text)) {
		v.raise(Dangerous, "runs a program or script that cannot be checked")
	}
	rest := args[1:]
	text := make([]string, len(rest))
	allKnown := true
	for i, a := range rest {
		text[i] = a.text
		allKnown = allKnown && a.known
	}
	has := func(flags ...string) bool {
		return slices.ContainsFunc(text, func(t string) bool { return slices.Contains(flags, t) })
	}
	// short reports a flag letter in a cluster such as -rf.
	short := func(letters string) bool {
		return slices.ContainsFunc(text, func(t string) bool {
			return len(t) > 1 && t[0] == '-' && t[1] != '-' && strings.ContainsAny(t[1:], letters)
		})
	}
	// long reports a long option, including an abbreviation of it.
	long := func(options ...string) bool {
		return slices.ContainsFunc(text, func(t string) bool {
			given, _, _ := strings.Cut(t, "=")
			return len(given) > 3 && strings.HasPrefix(given, "--") && slices.ContainsFunc(options, func(o string) bool {
				return strings.HasPrefix(o, given) || strings.HasPrefix(given, o)
			})
		})
	}
	// verbs are the words that are not options, such as "status" and "nginx".
	var verbs []string
	for _, t := range text {
		if !strings.HasPrefix(t, "-") {
			verbs = append(verbs, t)
		}
	}
	verb := func(i int) string {
		if i < len(verbs) {
			return verbs[i]
		}
		return ""
	}
	anyVerb := func(list ...string) bool {
		return slices.ContainsFunc(verbs, func(t string) bool { return slices.Contains(list, t) })
	}
	// sub is the subcommand, found only past options known to take no value, so
	// that an option's value is never mistaken for it.
	sub := func(flags string) string {
		known := set(flags)
		for _, t := range text {
			if !strings.HasPrefix(t, "-") {
				return t
			}
			given, _, hasValue := strings.Cut(t, "=")
			if !known[given] && !(hasValue && strings.HasPrefix(t, "--")) {
				return "?"
			}
		}
		return ""
	}
	change := func() { v.raise(Change, "may change the system ("+name+")") }
	// writes records the file named after an output option.
	writes := func(options ...string) {
		for i, t := range text {
			given, value, attached := strings.Cut(t, "=")
			switch {
			case slices.Contains(options, given) && attached:
				v.Overwrites = append(v.Overwrites, overwrite{dest: word{text: value, known: rest[i].known}})
			case slices.Contains(options, t) && i+1 < len(rest):
				v.Overwrites = append(v.Overwrites, overwrite{dest: rest[i+1]})
			}
		}
	}
	danger := func(reason string) { v.raise(Dangerous, reason) }
	readIf := func(ok bool) {
		if !ok || !allKnown {
			change()
		}
	}
	listing := name == "ls" || name == "stat" || name == "du" || name == "find"
	for _, a := range rest {
		t := a.text
		if secretPath(t) || a.glob && secretGlob(t) && !listing || !listing && slices.Contains([]string{".ssh", ".gnupg", ".aws"}, path.Base(t)) {
			danger("touches a file that holds secrets")
		}
	}

	if name == "env" && (short("S") || long("--split-string")) {
		danger("runs a command held in a string, which cannot be checked")
		return
	}
	if inner, ok := unwrap(name, rest); ok {
		if name == "sudo" || name == "doas" {
			v.raise(Change, "runs as another user")
			if (short("is") || long("--login", "--shell")) && len(inner) == 0 {
				danger("opens a root shell")
			}
			if short("e") || long("--edit") {
				danger("edits files as another user")
			}
		}
		if name == "xargs" && len(inner) > 0 {
			// What xargs appends is unknown.
			inner = append(slices.Clone(inner), word{text: "$?"})
		}
		if len(inner) > 0 {
			classifyCall(inner, v, depth+1)
		}
		return
	}

	// own is what this program does, apart from what was judged above.
	var own Verdict
	outer := v
	v = &own
	defer func() {
		// Anything that changes something is checked for the files that matter.
		if own.Level == Change && slices.ContainsFunc(verbs, func(t string) bool { return strings.Contains(t, "/") && protectedWrite(t) }) {
			own.raise(Dangerous, "changes a file that can lock you out or break the system")
		}
		for _, reason := range own.Reasons {
			outer.raise(own.Level, reason)
		}
		outer.Overwrites = append(outer.Overwrites, own.Overwrites...)
		outer.Moves = outer.Moves || own.Moves
	}()

	if reason, ok := destroyers[name]; ok {
		danger(reason)
		return
	}
	if strings.HasPrefix(name, "mkfs") || name == "mke2fs" {
		danger("formats a disk")
		return
	}
	if interpreter.MatchString(name) {
		awk := strings.HasSuffix(strings.TrimRight(name, "0123456789."), "awk")
		switch {
		case has("--version", "-V") && len(text) == 1:
		case awk && allKnown && !has("-f", "-i", "-E", "-l") && !long("--file", "--exec", "--include", "--load") && !slices.ContainsFunc(text, func(t string) bool {
			return strings.Contains(t, "system") || strings.ContainsAny(t, "|>@")
		}):
			change()
		default:
			danger("runs code that cannot be checked (" + name + ")")
		}
		return
	}

	switch name {
	case "sh", "bash", "dash", "zsh", "ksh", "fish", "ash":
		i := slices.IndexFunc(text, func(t string) bool {
			return strings.HasPrefix(t, "-") && !strings.HasPrefix(t, "--") && strings.Contains(t, "c")
		})
		if i >= 0 && i+1 < len(rest) && rest[i+1].known {
			change()
			classify(rest[i+1].text, v, depth+1)
		} else {
			danger("runs a script or input that cannot be checked")
		}
	case "watch":
		change()
		start := 0
		for start < len(text) && strings.HasPrefix(text[start], "-") {
			if text[start] == "-n" || text[start] == "--interval" {
				start++
			}
			start++
		}
		if !allKnown {
			danger("runs a command that is only known when it runs")
		} else if start < len(text) {
			classify(strings.Join(text[start:], " "), v, depth+1)
		}
	case "find":
		for i, t := range text {
			switch t {
			case "-delete":
				danger("deletes files")
			case "-exec", "-execdir", "-ok", "-okdir":
				change()
				end := i + 1
				for end < len(rest) && text[end] != ";" && text[end] != "+" {
					end++
				}
				if end > i+1 {
					classifyCall(rest[i+1:end], v, depth+1)
				}
			case "-fprint", "-fprintf", "-fls", "-fprint0":
				change()
			}
		}
		if !allKnown {
			change()
		}
	case "sed":
		scripts, safe := sedScripts(text)
		switch {
		case !safe || !allKnown || has("-f") || short("f") || long("--file") || slices.ContainsFunc(scripts, func(s string) bool { return !sedReads.MatchString(s) }):
			danger("is a sed script that cannot be checked, and sed can run commands")
		case short("i") || long("--in-place"):
			change()
		}
	case "sort":
		if long("--compress-program") {
			danger("runs another program")
		}
		writes("-o", "--output")
		readIf(!short("o") && !long("--output"))
	case "uniq":
		readIf(len(verbs) <= 1)
	case "xxd":
		readIf(len(verbs) <= 1 && !short("r") && !long("--revert"))
	case "file":
		readIf(!short("C") && !long("--compile"))
	case "less", "more":
		readIf(!short("oOk") && !long("--log-file", "--LOG-FILE", "--lesskey-file") && !slices.ContainsFunc(text, func(t string) bool { return strings.HasPrefix(t, "+") }))
	case "printf", "test", "[", "[[":
		if has("-v") {
			danger("can run code hidden in a variable name")
		}
	case "ss":
		if short("K") || long("--kill") {
			danger("closes network connections")
		}
		readIf(!short("D") && !long("--diag"))
	case "date":
		setting := short("s") || long("--set")
		for i, t := range text {
			positional := !strings.HasPrefix(t, "-") && !strings.HasPrefix(t, "+")
			if positional && !(i > 0 && (text[i-1] == "-d" || text[i-1] == "--date" || text[i-1] == "-r")) {
				setting = true
			}
		}
		readIf(!setting)
	case "hostname":
		readIf(!slices.ContainsFunc(text, func(t string) bool {
			return !slices.Contains([]string{"-f", "-i", "-I", "-s", "-d", "-A", "--fqdn", "--short", "--domain", "--ip-address", "--all-ip-addresses"}, t)
		}))
	case "env":
		readIf(len(verbs) == 0)
	case "command":
		readIf(short("vV"))
	case "dmesg":
		readIf(!short("CcnDE") && !long("--clear", "--read-clear", "--console-off", "--console-on", "--console-level"))
	case "journalctl":
		readIf(!long("--vacuum-size", "--vacuum-time", "--vacuum-files", "--rotate", "--flush", "--sync", "--relinquish-var", "--smart-relinquish-var", "--setup-keys", "--update-catalog", "--cursor-file"))
	case "systemctl":
		if anyVerb("reboot", "poweroff", "halt", "kexec", "rescue", "emergency", "isolate", "suspend", "hibernate") {
			danger("shuts down or restarts the server")
		}
		if anyVerb("stop", "disable", "mask", "kill") {
			danger("stops or disables a service")
		}
		switch sub("--no-pager --user --system --all -a -l --full --failed --no-legend --plain -q --quiet --type --state -t") {
		case "", "status", "show", "cat", "is-active", "is-enabled", "is-failed", "list-units", "list-unit-files", "list-timers", "list-sockets", "list-dependencies", "get-default":
			readIf(true)
		default:
			change()
		}
	case "service":
		if anyVerb("stop") {
			danger("stops a service")
		} else {
			readIf(verb(1) == "status" || has("--status-all"))
		}
	case "iptables", "ip6tables", "iptables-legacy", "iptables-nft":
		if short("ADIRPNEFXZ") || long("--append", "--delete", "--insert", "--replace", "--policy", "--new-chain", "--rename-chain", "--flush", "--delete-chain", "--zero") || !short("LS") && !long("--list", "--list-rules") {
			danger("changes the firewall, which can lock you out")
		} else {
			readIf(true)
		}
	case "nft":
		if verb(0) == "list" && !slices.ContainsFunc(text, func(t string) bool { return strings.Contains(t, ";") }) && !has("-f", "-i") {
			readIf(true)
		} else {
			danger("changes the firewall, which can lock you out")
		}
	case "ufw":
		if verb(0) == "status" || verb(0) == "show" {
			readIf(true)
		} else {
			danger("changes the firewall, which can lock you out")
		}
	case "firewall-cmd":
		if slices.ContainsFunc(text, func(t string) bool {
			return !strings.HasPrefix(t, "--list") && !strings.HasPrefix(t, "--get") && !strings.HasPrefix(t, "--query") && t != "--state" && !strings.HasPrefix(t, "--zone=") && t != "--permanent"
		}) {
			danger("changes the firewall, which can lock you out")
		}
	case "ip":
		looks := []string{"", "show", "list", "ls", "sh", "lst", "get"}
		if slices.Contains([]string{"a", "addr", "address", "r", "route"}, verb(0)) {
			looks = append(looks, "s")
		}
		if slices.Contains(looks, verb(1)) && !has("-b", "-batch", "-force", "--batch", "--force") {
			readIf(true)
		} else {
			danger("changes networking, which can lock you out")
		}
	case "ifconfig":
		if len(verbs) <= 1 {
			readIf(true)
		} else {
			danger("changes networking, which can lock you out")
		}
	case "ifdown", "ifup", "netplan":
		danger("changes networking, which can lock you out")
	case "nmcli", "networkctl", "resolvectl":
		if anyVerb("down", "delete", "del", "off", "reload", "apply", "modify", "mod", "up", "add", "reconfigure", "edit", "disconnect", "set") {
			danger("changes networking, which can lock you out")
		} else {
			change()
		}
	case "docker", "podman":
		switch {
		case anyVerb("rm", "rmi", "prune", "down", "remove", "leave"):
			danger("removes containers, images or data")
		case anyVerb("stop", "kill", "pause"):
			danger("stops running containers")
		case anyVerb("run", "exec", "create"):
			danger("runs a command inside a container, where it cannot be checked")
		}
		first := sub("")
		if slices.Contains([]string{"compose", "container", "image", "volume", "network", "system", "stack", "swarm"}, first) && len(text) > 1 {
			first = text[1]
		}
		readIf(slices.Contains([]string{"ps", "images", "logs", "inspect", "version", "info", "stats", "top", "port", "ls", "list", "df", "history", "diff"}, first))
	case "kubectl", "oc":
		if anyVerb("delete", "drain", "cordon", "replace", "exec", "cp") {
			danger("removes or disrupts cluster resources, or runs inside them")
		}
		if slices.ContainsFunc(verbs, func(t string) bool { return strings.HasPrefix(t, "secret") }) {
			danger("shows secrets")
		}
		readIf(slices.Contains([]string{"get", "describe", "logs", "top", "version", "explain", "api-resources", "cluster-info"}, sub("-A --all-namespaces")))
	case "helm":
		if anyVerb("uninstall", "delete", "rollback") {
			danger("removes or rolls back a release")
		} else {
			change()
		}
	case "terraform", "tofu":
		if anyVerb("destroy", "apply") {
			danger("can destroy infrastructure")
		} else {
			change()
		}
	case "git":
		switch {
		case has("-c") || long("--config-env", "--exec-path", "--upload-pack", "--receive-pack"):
			danger("changes git's settings for this run, which can run commands")
		case anyVerb("clean", "rm") || anyVerb("reset") && long("--hard") || anyVerb("stash") && anyVerb("drop", "clear") ||
			anyVerb("branch", "tag") && (short("dD") || long("--delete")) || anyVerb("push") && (short("fd") || long("--force", "--delete", "--mirror")) ||
			anyVerb("checkout", "restore", "switch") && (has(".", "--") || short("f") || long("--force")):
			danger("can discard work")
		}
		first := sub("--no-pager -P")
		readIf((first == "status" || first == "log" || first == "diff" || first == "show") && !long("--output", "--ext-diff"))
	case "apt", "apt-get", "aptitude", "dnf", "yum", "zypper", "apk", "snap", "flatpak":
		if has("-o", "-c") || long("--option", "--config-file", "--setopt") {
			danger("changes the package manager's settings, which can run commands")
		}
		if anyVerb("remove", "purge", "autoremove", "erase", "del", "uninstall", "dist-upgrade", "full-upgrade") {
			danger("removes or replaces packages")
		}
		switch sub("-q --quiet --installed --upgradable") {
		case "list", "show", "search", "info", "policy", "repolist":
			readIf(true)
		default:
			change()
		}
	case "pacman", "yay", "paru":
		first := ""
		if len(text) > 0 {
			first = text[0]
		}
		switch {
		case short("R") || long("--remove"):
			danger("removes packages")
		case strings.HasPrefix(first, "-Q") || first == "--query":
			readIf(true)
		default:
			change()
		}
	case "dpkg":
		switch {
		case long("--pre-invoke", "--post-invoke", "--status-logger"):
			danger("runs another command")
		case short("rP") || long("--remove", "--purge"):
			danger("removes packages")
		default:
			readIf(len(text) > 0 && slices.Contains([]string{"-l", "-L", "-s", "-S", "--list", "--listfiles", "--status", "--search"}, text[0]))
		}
	case "rpm":
		switch {
		case short("E") || long("--eval", "--define", "--pipe"):
			danger("can run commands through macros")
		case short("e") || long("--erase"):
			danger("removes packages")
		default:
			readIf(len(text) > 0 && (strings.HasPrefix(text[0], "-q") || text[0] == "--query"))
		}
	case "zfs", "zpool", "btrfs":
		if anyVerb("destroy", "delete", "remove", "rollback", "labelclear", "detach", "offline") {
			danger("can destroy data on a disk")
		} else {
			looks := []string{"list", "status", "get", "show", "df", "usage"}
			readIf(slices.Contains(looks, verb(0)) || name == "btrfs" && slices.Contains(looks, verb(1)))
		}
	case "rsync":
		switch {
		case long("--delete", "--delete-after", "--delete-before", "--delete-during", "--delete-excluded", "--remove-source-files"):
			danger("deletes files")
		case short("e") || long("--rsh", "--rsync-path"):
			danger("runs another program")
		default:
			change()
		}
	case "tar":
		if long("--checkpoint-action", "--to-command", "--use-compress-program", "--remove-files", "--absolute-names", "--rsh-command", "--info-script") ||
			short("IPF") || has("/") {
			danger("can run commands, delete files or write anywhere")
		} else {
			change()
		}
	case "zip":
		if short("mT") || long("--move", "--test", "--unzip-command") {
			danger("can delete files or run another program")
		} else {
			change()
		}
	case "crontab":
		switch {
		case short("l") && len(verbs) == 0 && !short("re"):
			readIf(true)
		default:
			danger("changes or deletes scheduled jobs, which run commands later")
		}
	case "chmod", "chown", "chgrp":
		if short("R") || long("--recursive") || slices.ContainsFunc(verbs, systemPath) {
			danger("changes permissions widely or on system files")
		} else {
			change()
		}
	case "mysql", "mariadb", "psql", "sqlite3", "redis-cli", "mongosh", "mongo":
		joined := strings.Join(text, " ")
		inline := has("-e", "-c") || long("--execute", "--command") || name == "sqlite3" && len(verbs) >= 2 || name == "redis-cli" && len(verbs) >= 1
		switch {
		case sqlDestroys.MatchString(joined) || anyVerb("shutdown", "SHUTDOWN"):
			danger("deletes data from a database or shuts it down")
		case databaseShell.MatchString(joined):
			danger("runs a shell command from inside the database client")
		case !allKnown || !inline:
			danger("reads statements that cannot be checked")
		default:
			change()
		}
	case "mv", "cp", "ln", "tee", "install":
		last := verb(len(verbs) - 1)
		var operands []word
		for _, a := range rest {
			if !strings.HasPrefix(a.text, "-") {
				operands = append(operands, a)
			}
		}
		switch n := len(operands); {
		case short("t") || long("--target-directory"):
			danger("may overwrite files, and which cannot be told")
		case name == "tee" && !short("a") && !long("--append"):
			for _, o := range operands {
				v.Overwrites = append(v.Overwrites, overwrite{dest: o})
			}
		case name != "tee" && n >= 2 && !short("n") && !long("--no-clobber"):
			var sources []string
			for _, o := range operands[:n-1] {
				sources = append(sources, o.text)
			}
			v.Overwrites = append(v.Overwrites, overwrite{dest: operands[n-1], sources: sources})
		}
		if slices.ContainsFunc(verbs, protectedWrite) && name != "cp" || len(verbs) > 0 && (name == "tee" && slices.ContainsFunc(verbs, systemPath) || name != "tee" && systemPath(last)) ||
			name == "mv" && slices.ContainsFunc(verbs, systemPath) || last == "/dev/null" || name == "cp" && verb(0) == "/dev/null" {
			danger("overwrites or moves system files")
		} else {
			change()
		}
	case "ssh", "scp", "sftp":
		danger("works on another machine, where it cannot be checked")
	case "curl", "wget":
		if name == "curl" {
			writes("-o", "--output")
		} else {
			writes("-O", "--output-document")
		}
		switch {
		case !allKnown:
			danger("sends something only known when it runs to another machine")
		case short("dFTK") && name == "curl" || long("--data", "--data-binary", "--data-raw", "--data-urlencode", "--form", "--upload-file", "--config", "--post-data", "--post-file", "--body-file", "--use-askpass"):
			danger("sends data to another machine")
		default:
			change()
		}
	case "ping", "traceroute", "tracepath", "dig", "nslookup", "host":
		// The names looked up can carry data away, so these are not read-only.
		if !allKnown {
			danger("sends something only known when it runs to another machine")
		}
		v.raise(Change, "sends traffic to another machine")
	default:
		switch {
		case !readers[name]:
			change()
		case !plainText[name]:
			// What would be read is not known.
			readIf(true)
		}
	}
}

var databaseShell = regexp.MustCompile(`\\!|\.(shell|system)\b|(?i)\bsystem\s|\\copy\b.*\bprogram\b|(?i)\bcopy\b.*\bprogram\b`)

// sedReads matches the sed scripts that can only print, drop or substitute. The
// e, r and w commands and flags, which run commands or touch files, never match.
var sedReads = func() *regexp.Regexp {
	address := `(?:[0-9]+|\$|/(?:\\.|[^/\\])*/)`
	sub := `s(?:/(?:\\.|[^/\\])*/(?:\\.|[^/\\])*/|\|(?:\\.|[^|\\])*\|(?:\\.|[^|\\])*\||#(?:\\.|[^#\\])*#(?:\\.|[^#\\])*#)[gpiI0-9]*`
	command := `\s*(?:` + address + `(?:\s*,\s*` + address + `)?)?\s*!?\s*(?:[pdqlnN=]|` + sub + `)\s*`
	return regexp.MustCompile(`^` + command + `(?:;` + command + `)*;?$`)
}()

// sedScripts picks the scripts out of sed's arguments. It is not safe to judge
// them if there is an option it does not know.
func sedScripts(args []string) (scripts []string, safe bool) {
	explicit := false
	var positional []string
	for i := 0; i < len(args); i++ {
		t := args[i]
		switch {
		case t == "-e" || t == "--expression":
			if i+1 >= len(args) {
				return nil, false
			}
			i++
			scripts, explicit = append(scripts, args[i]), true
		case strings.HasPrefix(t, "--expression="):
			scripts, explicit = append(scripts, strings.TrimPrefix(t, "--expression=")), true
		case slices.Contains([]string{"--quiet", "--silent", "--regexp-extended", "--in-place", "--separate", "--null-data"}, t) || strings.HasPrefix(t, "--in-place="):
		case strings.HasPrefix(t, "--"):
			return nil, false
		case strings.HasPrefix(t, "-") && len(t) > 1:
			// -i may carry a suffix; the others are plain letters.
			if letters, _, _ := strings.Cut(t[1:], "i"); strings.Trim(letters, "nErsz") != "" {
				return nil, false
			}
		default:
			positional = append(positional, t)
		}
	}
	if !explicit {
		if len(positional) == 0 {
			return nil, true
		}
		scripts = positional[:1]
	}
	return scripts, true
}

// unwrap returns the command a wrapper such as sudo or timeout goes on to run.
func unwrap(name string, args []word) ([]word, bool) {
	// The options that take a separate value: letters, then long names.
	valued := map[string]struct {
		letters string
		long    []string
	}{
		"sudo":    {"ughpCDrtU", []string{"--user", "--group", "--host", "--prompt", "--chdir", "--role", "--type", "--other-user", "--close-from"}},
		"doas":    {"uC", nil},
		"nice":    {"n", []string{"--adjustment"}},
		"timeout": {"sk", []string{"--signal", "--kill-after"}},
		"xargs":   {"InPdELsa", []string{"--max-args", "--max-procs", "--delimiter", "--arg-file", "--max-lines", "--max-chars"}},
		"stdbuf":  {"ioe", []string{"--input", "--output", "--error"}},
		"ionice":  {"cnp", []string{"--class", "--classdata", "--pid"}},
		"time":    {"of", []string{"--output", "--format"}},
		"env":     {"uC", []string{"--unset", "--chdir"}},
		"exec":    {"a", nil},
		"nohup":   {}, "setsid": {}, "busybox": {}, "toybox": {}, "builtin": {}, "command": {},
	}
	spec, ok := valued[name]
	if !ok {
		return nil, false
	}
	i := 0
	for i < len(args) {
		t := args[i].text
		switch {
		case t == "--":
			i++
		case strings.HasPrefix(t, "--"):
			given, _, attached := strings.Cut(t, "=")
			i++
			if !attached && slices.ContainsFunc(spec.long, func(o string) bool { return strings.HasPrefix(o, given) }) {
				i++
			}
			continue
		case strings.HasPrefix(t, "-") && len(t) > 1:
			// command -v only reports where a program is.
			if name == "command" && strings.ContainsAny(t, "vV") {
				return nil, false
			}
			i++
			// In a cluster such as -Eu the first letter that takes a value ends
			// it, using the next argument if nothing follows.
			if j := strings.IndexAny(t[1:], spec.letters); spec.letters != "" && j >= 0 && j == len(t)-2 {
				i++
			}
			continue
		case t == "-" && name == "env":
			i++
			continue
		case strings.Contains(t, "=") && (name == "env" || name == "sudo"):
			i++
			if key, _, _ := strings.Cut(t, "="); runsCode.MatchString(key) {
				return []word{{text: "eval", known: true}}, true
			}
			continue
		}
		break
	}
	if name == "timeout" {
		i++ // the duration
	}
	if i >= len(args) {
		// env on its own prints the environment rather than running anything.
		if name == "env" || name == "command" {
			return nil, false
		}
		return nil, true
	}
	return args[i:], true
}
