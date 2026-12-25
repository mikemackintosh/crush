package commandrules

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func names(rules []Rule) []string {
	var out []string
	for _, r := range rules {
		out = append(out, r.String())
	}
	return out
}

func TestInspectRemembersSimilarCommands(t *testing.T) {
	t.Parallel()
	for command, want := range map[string][]string{
		`ssh spark uptime`:                                {"ssh spark: uptime …"},
		`ssh me@10.0.0.1 "docker logs -f web"`:            {"ssh me@10.0.0.1: docker logs …"},
		`ssh spark 'docker ps | grep web 2>/dev/null'`:    {"ssh spark: docker ps …", "ssh spark: grep …"},
		`ssh -o BatchMode=yes -p 22 spark ls /srv/*.yaml`: nil, // The glob is expanded here, not there.
		`ssh -o BatchMode=yes -p 22 spark 'ls /srv/*'`:    {"ssh -p 22 spark: ls …"},
		`ssh spark sudo -n systemctl restart web`:         {"ssh spark: sudo systemctl restart …"},
		`sudo -n systemctl restart web`:                   {"sudo systemctl restart …"},
		`sudo -u web cat /etc/hosts`:                      {"sudo -u web cat …"},
		`cd x && sudo ls /root`:                           {"sudo ls …"},
	} {
		got := Inspect(command)
		require.True(t, got.Gated(), command)
		require.Equal(t, want, names(got.Rules), command)
	}
}

// A program that can run other programs, or destroy things, must not be left
// open: allowing one call of it would allow every other.
func TestInspectRemembersOnlyTheExactCommand(t *testing.T) {
	t.Parallel()
	for command, want := range map[string]string{
		`ssh spark 'rm /tmp/x'`:                 "ssh spark: rm /tmp/x",
		`ssh spark 'rm *'`:                      "ssh spark: rm *",
		`ssh spark "bash -c 'id'"`:              "ssh spark: bash -c 'id'",
		`ssh spark docker exec web sh`:          "ssh spark: docker exec web sh",
		`ssh spark docker -H tcp://x logs web`:  "ssh spark: docker -H tcp://x logs web",
		`sudo -E cat /etc/hosts`:                "sudo -E cat /etc/hosts",
		`sudo -s`:                               "sudo -s",
		`sudo PATH=/tmp cat x`:                  "sudo 'PATH=/tmp' cat x",
		`sudo find / -name x`:                   "sudo find / -name x",
		`sudo ./cat x`:                          "sudo ./cat x",
		`ssh spark sudo find / -name x -delete`: "ssh spark: sudo find / -name x -delete",
	} {
		require.Equal(t, []string{want}, names(Inspect(command).Rules), command)
	}
}

// These have to be asked about every time: the text does not say what will
// run, or an option makes ssh do something besides the command.
func TestInspectRefusesToRemember(t *testing.T) {
	t.Parallel()
	for _, command := range []string{
		`ssh $HOST uptime`,
		`ssh spark "cat $FILE"`,
		`ssh spark 'cat $(id)'`,
		`ssh spark 'uptime > /etc/passwd'`,
		`ssh spark 'uptime & id'`,
		`ssh spark`,
		`ssh -o ProxyCommand=evil spark uptime`,
		`ssh -oProxyCommand=evil spark uptime`,
		`ssh -o "ProxyCommand evil" spark uptime`,
		`ssh spark -o ProxyCommand=evil uptime`,
		`ssh -F evil.conf spark uptime`,
		`ssh -L 80:x:80 spark uptime`,
		`PATH=/tmp ssh spark uptime`,
		`/tmp/ssh spark uptime`,
		`sudo rm -rf /x`,
		`sudo cat ~/x`,
	} {
		got := Inspect(command)
		require.True(t, got.Gated(), command)
		require.Empty(t, got.Rules, command)
	}
}

func TestInspectIgnoresOtherCommands(t *testing.T) {
	t.Parallel()
	for _, command := range []string{`echo ssh spark`, `ssh-keygen -l`, `git commit -m "sudo x"`, `if`} {
		require.False(t, Inspect(command).Gated(), command)
	}
	require.True(t, Inspect(`echo $(ssh spark uptime)`).Gated())
}

// Only a lone call may skip the usual prompt. Otherwise a rule for uptime
// would carry along whatever is written next to it.
func TestStandalone(t *testing.T) {
	t.Parallel()
	require.True(t, Inspect(`ssh spark uptime 2>&1`).Standalone)
	for _, command := range []string{
		`ssh spark uptime; make deploy`, `ssh spark uptime | sh`, `ssh spark uptime > .bashrc`,
		`echo $(ssh spark uptime)`, `ssh spark uptime &`,
	} {
		require.False(t, Inspect(command).Standalone, command)
	}
}

func TestForbidden(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		{"sudo", "rm", "x"}, {"sudo", "-n", "/bin/rm", "x"}, {"/usr/bin/sudo", "rmdir", "x"},
		{"sudo", "-E", "rm", "x"}, {"sudo", "A=b", "rm", "x"},
	} {
		require.True(t, Forbidden(args), args)
	}
	require.False(t, Forbidden([]string{"sudo", "ls", "rm"}))
	require.False(t, Forbidden([]string{"ssh", "spark", "rm x"}), "asked about, not blocked")
}

func TestStoreIsPerProject(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	rules := Inspect(`ssh spark uptime`).Rules
	require.False(t, Allowed("/a", rules))
	require.NoError(t, Add("/a", rules))
	require.NoError(t, Add("/a/", rules))
	require.True(t, Allowed("/a", Inspect(`ssh spark uptime -p`).Rules))
	require.False(t, Allowed("/a", Inspect(`ssh other uptime`).Rules))
	require.False(t, Allowed("/a", Inspect(`ssh spark 'uptime; reboot'`).Rules))
	require.False(t, Allowed("/b", rules))
	require.False(t, Allowed("/a", nil))

	saved, err := List("/a")
	require.NoError(t, err)
	require.Len(t, saved, 1)
	require.NoError(t, Remove("/a", saved))
	require.False(t, Allowed("/a", rules))
}

// A damaged file must not allow anything, nor be replaced with an empty one.
func TestDamagedStore(t *testing.T) {
	t.Setenv("CRUSH_GLOBAL_DATA", t.TempDir())
	require.NoError(t, os.WriteFile(storePath(), []byte("{"), 0o600))
	rules := Inspect(`ssh spark uptime`).Rules
	require.False(t, Allowed("/a", rules))
	require.Error(t, Add("/a", rules))
	data, err := os.ReadFile(storePath())
	require.NoError(t, err)
	require.Equal(t, "{", string(data))
}
