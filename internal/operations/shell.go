package operations

// Linux refuses a single exec argument longer than 128 KiB (MAX_ARG_STRLEN)
// with E2BIG before the shell even starts, so the command produces no output
// at all. Software-market stack scripts (LNMP and friends) are 200-300 KiB
// once encoded, so long commands travel on standard input instead.

// MaxShellArgument is the longest command passed as `sh -c <command>`.
const MaxShellArgument = 96 << 10

// StdinShellScript reads the whole command from standard input before it
// runs, so nothing the command starts can consume part of the script.
const StdinShellScript = `C=$(cat); eval "$C"`

// ShellInvocation returns the /bin/sh arguments and the standard input for a
// fixed operation command.
func ShellInvocation(command string) (args []string, stdin string) {
	if len(command) <= MaxShellArgument {
		return []string{"-c", command}, ""
	}
	return []string{"-c", StdinShellScript}, command
}
