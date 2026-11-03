package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	flag "github.com/spf13/pflag"
)

func listenerOutput(pid, port int) string {
	return "p" + strconv.Itoa(pid) + "\nf6\nn127.0.0.1:" + strconv.Itoa(port) + "\n"
}

func threeServersCommander() *FakeCommander {
	opsArgv := "/Users/u/.ops/bin/finally server --instance ops -p 8098 -b 7881 -c 5 --read-only -t s3cret-tok"
	return &FakeCommander{RunResults: map[string]RunCallResult{
		"ps -ww -U 501 -o pid=,command=": {Stdout: " 4100 /usr/local/bin/finally server\n" +
			" 4200 /Users/u/.local/bin/finally server --instance demo\n" +
			" 6142 " + opsArgv + "\n" +
			" 7000 ttyd -i 127.0.0.1 -p 7881 -W tmux -S /tmp/tmux-501/finally-ops attach\n" +
			" 7100 /usr/local/bin/finally status\n"},
		"lsof -nP -a -p 4100 -iTCP -sTCP:LISTEN -Fn": {Stdout: listenerOutput(4100, 8088)},
		"lsof -nP -a -p 4200 -iTCP -sTCP:LISTEN -Fn": {Stdout: listenerOutput(4200, 18814)},
		"lsof -nP -a -p 6142 -iTCP -sTCP:LISTEN -Fn": {Stdout: listenerOutput(6142, 8098)},
		"ps -E -ww -o command= -p 4100":              {Stdout: "/usr/local/bin/finally server HOME=/Users/u\n"},
		"ps -E -ww -o command= -p 4200":              {Stdout: "/Users/u/.local/bin/finally server --instance demo HOME=/Users/u\n"},
		"ps -E -ww -o command= -p 6142":              {Stdout: opsArgv + " TMUX_TMPDIR=/Users/u/.ops/tmux HOME=/Users/u\n"},
	}}
}

func TestFindServers_EveryFinallyServerOfThisUser(t *testing.T) {
	rows := findServers(threeServersCommander(), 501)
	want := []serverRow{
		{Instance: "default", URL: "http://127.0.0.1:8088", Socket: "/tmp/tmux-501/finally", PID: 4100, Port: 8088},
		{Instance: "demo", URL: "http://127.0.0.1:18814", Socket: "/tmp/tmux-501/finally-demo", PID: 4200, Port: 18814},
		{Instance: "ops", URL: "http://127.0.0.1:8098", Socket: "/Users/u/.ops/tmux/tmux-501/finally-ops", PID: 6142, Port: 8098},
	}
	if len(rows) != len(want) {
		t.Fatalf("want %d rows, got %d: %+v", len(want), len(rows), rows)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("row %d: want %+v, got %+v", i, want[i], rows[i])
		}
	}
}

func TestFindServers_SkipsServerWithoutListenerAndUnreadableEnvIsUnknown(t *testing.T) {
	fc := &FakeCommander{RunResults: map[string]RunCallResult{
		"ps -ww -U 501 -o pid=,command=": {Stdout: "5100 /usr/local/bin/finally server --instance=gone\n" +
			"5200 /usr/local/bin/finally server --instance demo\n"},
		"lsof -nP -a -p 5200 -iTCP -sTCP:LISTEN -Fn": {Stdout: listenerOutput(5200, 18814)},
	}}
	rows := findServers(fc, 501)
	if len(rows) != 1 {
		t.Fatalf("want only demo, got %+v", rows)
	}
	if rows[0].Instance != "demo" || rows[0].Socket != "?" || rows[0].Port != 18814 {
		t.Errorf("want demo on 18814 with socket ?, got %+v", rows[0])
	}
}

func TestSessionsCell_CountTokenRequiredNoAnswer(t *testing.T) {
	stub := newFinallyStub(t, `{"instance":"demo","sessions":[{"id":"s1"},{"id":"s2"}]}`, nil)
	if got := sessionsCell(stub.port); got != "2 session(s)" {
		t.Errorf("200 with 2 sessions: got %q", got)
	}
	forbidden := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	defer forbidden.Close()
	if got := sessionsCell(portOf(t, forbidden.URL)); got != "token required" {
		t.Errorf("403: got %q", got)
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closedPort := portOf(t, closed.URL)
	closed.Close()
	if got := sessionsCell(closedPort); got != "no answer" {
		t.Errorf("closed port: got %q", got)
	}
}

func portOf(t *testing.T, raw string) int {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(u.Port())
	return p
}

func sampleRows() []serverRow {
	rows := findServers(threeServersCommander(), 501)
	cells := []string{"0 session(s)", "2 session(s)", "token required"}
	for i := range rows {
		if i < len(cells) {
			rows[i].Sessions = cells[i]
		}
	}
	return rows
}

func TestRenderInstances_RowPerServerNoToken(t *testing.T) {
	rows := sampleRows()
	out := renderInstances(rows)
	if !strings.HasPrefix(out, "3 finally server(s) running:\n") {
		t.Errorf("header missing:\n%s", out)
	}
	for _, want := range []string{
		"  default  http://127.0.0.1:8088  pid 4100  socket /tmp/tmux-501/finally  0 session(s)\n",
		"  demo  http://127.0.0.1:18814  pid 4200  socket /tmp/tmux-501/finally-demo  2 session(s)\n",
		"  ops  http://127.0.0.1:8098  pid 6142  socket /Users/u/.ops/tmux/tmux-501/finally-ops  token required\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing row %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "s3cret-tok") {
		t.Errorf("token leaked:\n%s", out)
	}
}

func TestStatusHint_ExactCommandPerRow(t *testing.T) {
	cases := []struct {
		row  serverRow
		want string
	}{
		{serverRow{Instance: "default", Port: 8088, Sessions: "0 session(s)"}, "finally status --instance default"},
		{serverRow{Instance: "demo", Port: 18814, Sessions: "2 session(s)"}, "finally status --instance demo"},
		{serverRow{Instance: "ops", Port: 8098, Sessions: "token required"}, "finally status --instance ops -p 8098 -t <token>"},
		{serverRow{Instance: "demo", Port: 18814, Sessions: "token required"}, "finally status --instance demo -t <token>"},
		{serverRow{Instance: "default", Port: 9000, Sessions: "no answer"}, "finally status --instance default -p 9000"},
	}
	for _, c := range cases {
		if got := statusHint(c.row); got != c.want {
			t.Errorf("%+v: want %q, got %q", c.row, c.want, got)
		}
	}
}

func TestStatusWithoutTarget_ListsAndHints(t *testing.T) {
	rows := sampleRows()
	text, code := statusWithoutTarget(rows)
	if code != 0 {
		t.Errorf("a list exits 0, got %d", code)
	}
	if !strings.HasPrefix(text, renderInstances(rows)) {
		t.Errorf("text must open with the instances list:\n%s", text)
	}
	for _, want := range []string{
		"try: finally status --instance default\n",
		"try: finally status --instance demo\n",
		"try: finally status --instance ops -p 8098 -t <token>\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing hint %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "s3cret-tok") {
		t.Errorf("token leaked:\n%s", text)
	}
	none, code := statusWithoutTarget(nil)
	if code != 1 {
		t.Errorf("no server exits 1, got %d", code)
	}
	if !strings.Contains(none, "no finally server running") || !strings.Contains(none, "finally server --instance <name>") {
		t.Errorf("empty list text: %q", none)
	}
}

func TestStatusListsInstances_OnlyWithoutInstanceAndPort(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{nil, true},
		{[]string{"--json"}, true},
		{[]string{"--instance", "demo"}, false},
		{[]string{"-p", "8098"}, false},
	}
	for _, c := range cases {
		fs := flag.NewFlagSet("status", flag.ContinueOnError)
		addTargetFlags(fs)
		fs.BoolP("json", "j", false, "")
		if err := fs.Parse(c.args); err != nil {
			t.Fatal(err)
		}
		if got := statusListsInstances(fs); got != c.want {
			t.Errorf("%v: want %v, got %v", c.args, c.want, got)
		}
	}
}
