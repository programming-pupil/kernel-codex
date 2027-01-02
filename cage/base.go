package cage

// rule is a rule that is always the same, and what it is for: each was taken out, and somebody missed it (Lesson 120).
type rule struct{ why, rule string }

// base is what programs do besides opening files, for a cage that lets nothing by itself. It began as nothing, and a rule
// was added when a program did not get on. Codex began from the other side, with Chrome's, and has more.
var base = []rule{
	{"a shell starts commands, which is what it is for", "(allow process-exec*)"},
	{"and does so by making a second one of itself: pipes, git, go build", "(allow process-fork)"},
	{"what is called how, how big it is, when it was changed: see reading", "(allow file-read-metadata)"},
	{"stop what it started, and nothing else: kill $!, timeout, go test", "(allow signal (target same-sandbox))"},
	{"what machine this is: go, node and a login zsh do not start without", "(allow sysctl-read)"},
	{"count who is at work: Python's multiprocessing", "(allow ipc-posix-sem)"},
	{"what the user is called: id, ls -l, node's os.userInfo", `(allow mach-lookup (global-name "com.apple.system.opendirectoryd.libinfo"))`},
	{"where the user's temporary folder is: Apple's git, which says that it does not know before each answer without this", `(allow mach-lookup (global-name "com.apple.bsd.dirhelper"))`},
	{"ask a terminal how wide it is: stty, less", `(allow file-ioctl (subpath "/dev"))`},
	{"open one of its own: Python's pty, script", "(allow pseudo-tty)"},
}

// looking is what a program does that only looks, and that is to write all the same.
var looking = []rule{
	{"Apple's diff makes a copy of what comes through a pipe, and always there: git show HEAD:a | diff - a", "(allow " + reading + " " + writing + ` (regex "^/private/tmp/diff[.][A-Za-z0-9]+$"))`},
}

// devices are what may be written to that is no file.
var devices = []rule{
	{">/dev/null, and what is open already: >/dev/stderr", `(allow file-read-data file-write-data (literal "/dev/null") (literal "/dev/zero") (literal "/dev/tty") (subpath "/dev/fd"))`},
	{"a terminal that it opened in here, and none of the user's other windows: who can write to one can clear it, and call it something else", `(allow file-read-data file-write* (literal "/dev/ptmx") (require-all (regex "^/dev/ttys[0-9]+$") (extension "com.apple.sandbox.pty")))`},
}

// readOnly and typing are what Codex has, for the same (sandboxing/src/seatbelt.rs). Nobody missed them.
var (
	readOnly = rule{"two calls that change a file which was only opened to be read", "(deny system-fcntl (fcntl-command 80 110))"}
	typing   = rule{"put letters into the terminal as if the user had typed them: whoever reads there next would run them", "(deny file-ioctl (ioctl-command 2147578994))"} // TIOCSTI
)

// minimal is what access.Minimal stands for here: what came with the system, and what tools are installed from.
var minimal = []string{
	"/System", "/usr", "/bin", "/sbin", "/opt", "/Library/Apple", "/Library/Developer", "/Library/Frameworks", "/Library/Preferences",
	"/private/etc", "/private/var/db", "/private/var/select", "/dev",
}

// networkServices are who a program asks that goes to the network, besides the network.
var networkServices = []string{
	"com.apple.SystemConfiguration.configd", "com.apple.SystemConfiguration.DNSConfiguration", "com.apple.trustd", "com.apple.trustd.agent", "com.apple.SecurityServer",
}
