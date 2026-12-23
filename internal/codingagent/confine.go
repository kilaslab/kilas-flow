package codingagent

// domain is what an agent's process may reach once it is confined. Anything not
// listed is closed, to it and to everything it starts.
type domain struct {
	// Read holds directories and files that may be read, and run.
	Read []string `json:"read"`
	// Write holds directories in which files may also be created, changed and
	// removed.
	Write []string `json:"write"`
	// Ports are the TCP ports that may be connected to. Only the run's own
	// loopback proxies are ever listed: everything else an agent reaches, it
	// reaches through them.
	Ports []int `json:"ports"`
	// CountedMemory refuses memory that is in no process's own count: shared
	// memory with a number, and files without a name. It is for a program whose
	// memory is limited by adding up its processes'.
	CountedMemory bool `json:"countedMemory,omitempty"`
	// AskSignals has the supervisor keep signals inside the run also where
	// landlock can. Only tests set it: a kernel that needs it is rare there.
	AskSignals bool `json:"askSignals,omitempty"`
}

// systemReadPaths are what a program needs to start at all: libraries, tools,
// certificates, and what a runtime asks the kernel about the machine.
//
// /proc itself is not among them, though much expects it: a process's directory
// there holds its environment, and landlock was seen not to refuse reading that
// of a process outside the domain. A program the agent starts therefore has no
// /proc/self, which costs a shell its `<(…)`.
//
// Of /etc only what programs look up is here, since services keep their
// settings and keys there, KilasFlow's own among them.
var systemReadPaths = []string{
	"/usr", "/bin", "/sbin", "/lib", "/lib64", "/lib32", "/nix/store",
	"/etc/ssl", "/etc/pki", "/etc/ca-certificates", "/etc/ca-certificates.conf", "/etc/crypto-policies",
	"/etc/ld.so.cache", "/etc/ld.so.conf", "/etc/ld.so.conf.d", "/etc/alternatives",
	"/etc/passwd", "/etc/group", "/etc/nsswitch.conf", "/etc/hosts", "/etc/host.conf", "/etc/resolv.conf", "/etc/services", "/etc/protocols",
	"/etc/localtime", "/etc/timezone", "/etc/os-release", "/etc/debian_version", "/etc/alpine-release", "/etc/mime.types", "/etc/gitconfig",
	"/proc/cpuinfo", "/proc/meminfo", "/proc/stat", "/proc/loadavg", "/proc/uptime", "/proc/version", "/proc/filesystems", "/proc/sys",
	"/sys/devices/system", "/sys/fs/cgroup", "/sys/kernel/mm/transparent_hugepage",
	// /etc/resolv.conf is a link to here where systemd manages it.
	"/run/systemd/resolve",
}

// devicePaths may be read and written; a shell without /dev/null runs nothing.
// Terminals are not among them: /dev/pts holds every one this user has open, and
// whoever opens another's reads what is typed there. A program that makes a
// terminal of its own, as script does, goes without.
var devicePaths = []string{"/dev/null", "/dev/zero", "/dev/full", "/dev/random", "/dev/urandom", "/dev/tty"}
