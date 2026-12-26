package iostreams

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStopAlternateScreenBuffer(t *testing.T) {
	ios, _, stdout, _ := Test()
	ios.SetAlternateScreenBufferEnabled(true)

	ios.StartAlternateScreenBuffer()
	fmt.Fprint(ios.Out, "test")
	ios.StopAlternateScreenBuffer()

	// Stopping a subsequent time should no-op.
	ios.StopAlternateScreenBuffer()

	const want = "\x1b[?1049htest\x1b[?1049l"
	if got := stdout.String(); got != want {
		t.Errorf("after IOStreams.StopAlternateScreenBuffer() got %q, want %q", got, want)
	}
}

func TestIOStreams_pager(t *testing.T) {
	t.Skip("TODO: fix this test in race detection mode")
	ios, _, stdout, _ := Test()
	ios.SetStdoutTTY(true)
	ios.SetPager(fmt.Sprintf("%s -test.run=TestHelperProcess --", os.Args[0]))
	t.Setenv("GH_WANT_HELPER_PROCESS", "1")
	if err := ios.StartPager(); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintln(ios.Out, "line1"); err != nil {
		t.Errorf("error writing line 1: %v", err)
	}
	if _, err := fmt.Fprintln(ios.Out, "line2"); err != nil {
		t.Errorf("error writing line 2: %v", err)
	}
	ios.StopPager()
	wants := "pager: line1\npager: line2\n"
	if got := stdout.String(); got != wants {
		t.Errorf("expected %q, got %q", wants, got)
	}
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GH_WANT_HELPER_PROCESS") != "1" {
		return
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		fmt.Printf("pager: %s\n", scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "error reading stdin: %v", err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestStartPager_noExecutable(t *testing.T) {
	tests := []struct {
		name  string
		pager string
	}{
		{name: "whitespace only", pager: "   "},
		{name: "tabs and newlines", pager: "\t\r\n"},
		{name: "comment only", pager: "#"},
		{name: "comment with text", pager: "# no executable"},
		{name: "env assignment only", pager: "FOO=bar"},
		{name: "multiple env assignments only", pager: "FOO=bar BAZ=qux"},
		{name: "quoted empty argument", pager: `""`},
		{name: "single-quoted empty argument", pager: `''`},
		{name: "env assignment then quoted empty argument", pager: `FOO=bar ""`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ios, _, stdout, _ := Test()
			ios.SetStdoutTTY(true)
			ios.SetPager(tt.pager)

			require.NoError(t, ios.StartPager())
			_, err := fmt.Fprintln(ios.Out, "hello world")
			require.NoError(t, err)
			ios.StopPager()

			assert.Equal(t, "hello world\n", stdout.String())
			assert.Nil(t, ios.pagerProcess)
		})
	}
}

func TestStartPager_commandWithEnvPrefix(t *testing.T) {
	helper := fmt.Sprintf("%s -test.run=TestPagerEnvHelperProcess --", os.Args[0])

	tests := []struct {
		name    string
		pager   string
		wantEnv string
	}{
		{
			name:    "pager with argument",
			pager:   helper + " -arg",
			wantEnv: "",
		},
		{
			name:    "env prefix pager with argument",
			pager:   "PAGER_TEST_ENV=from-prefix " + helper + " -arg",
			wantEnv: "from-prefix",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outFile := filepath.Join(t.TempDir(), "pager.out")
			ios, _, _, _ := Test()
			ios.SetStdoutTTY(true)
			ios.SetPager(tt.pager)
			t.Setenv("GH_WANT_PAGER_ENV_HELPER", "1")
			t.Setenv("PAGER_TEST_ENV", "")
			t.Setenv("PAGER_HELPER_OUT", outFile)

			require.NoError(t, ios.StartPager())
			_, err := fmt.Fprintln(ios.Out, "hello world")
			require.NoError(t, err)
			ios.StopPager()

			got, err := os.ReadFile(outFile)
			require.NoError(t, err)
			want := fmt.Sprintf("env=%s\nargs=[-arg]\npager: hello world\n", tt.wantEnv)
			assert.Equal(t, want, string(got))
		})
	}
}

func TestStartPager_missingExecutable(t *testing.T) {
	ios, _, _, _ := Test()
	ios.SetStdoutTTY(true)
	ios.SetPager("__gh_pager_missing_executable__")

	err := ios.StartPager()
	require.Error(t, err)
	assert.Nil(t, ios.pagerProcess)
}

func TestParsePagerCommand(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantEnv  []string
		wantArgs []string
	}{
		{name: "plain pager", args: []string{"less"}, wantArgs: []string{"less"}},
		{name: "pager with argument", args: []string{"less", "-R"}, wantArgs: []string{"less", "-R"}},
		{name: "env prefix", args: []string{"ENV=val", "pager", "-arg"}, wantEnv: []string{"ENV=val"}, wantArgs: []string{"pager", "-arg"}},
		{name: "multiple env prefixes", args: []string{"FOO=bar", "BAZ=qux", "less", "-R"}, wantEnv: []string{"FOO=bar", "BAZ=qux"}, wantArgs: []string{"less", "-R"}},
		{name: "env only", args: []string{"FOO=bar"}, wantEnv: []string{"FOO=bar"}},
		{name: "quoted empty argument", args: []string{""}, wantArgs: []string{""}},
		{name: "equals in executable name is not an assignment", args: []string{"./foo=bar"}, wantArgs: []string{"./foo=bar"}},
		{name: "assignment-like argument after executable", args: []string{"less", "FOO=bar"}, wantArgs: []string{"less", "FOO=bar"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env, cmd := parsePagerCommand(tt.args)
			assert.Equal(t, tt.wantEnv, env)
			assert.Equal(t, tt.wantArgs, cmd)
		})
	}
}

func TestIsPagerEnvAssignment(t *testing.T) {
	tests := []struct {
		arg  string
		want bool
	}{
		{arg: "FOO=bar", want: true},
		{arg: "FOO=", want: true},
		{arg: "_FOO=1", want: true},
		{arg: "F1=1", want: true},
		{arg: "=bar", want: false},
		{arg: "1FOO=bar", want: false},
		{arg: "FOO-BAR=1", want: false},
		{arg: "FOO", want: false},
		{arg: "./FOO=bar", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			assert.Equal(t, tt.want, isPagerEnvAssignment(tt.arg))
		})
	}
}

func TestPagerEnvHelperProcess(t *testing.T) {
	if os.Getenv("GH_WANT_PAGER_ENV_HELPER") != "1" {
		return
	}

	out, err := os.Create(os.Getenv("PAGER_HELPER_OUT"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "error creating helper output: %v", err)
		os.Exit(1)
	}

	fmt.Fprintf(out, "env=%s\n", os.Getenv("PAGER_TEST_ENV"))

	var helperArgs []string
	for i, arg := range os.Args {
		if arg == "--" {
			helperArgs = os.Args[i+1:]
			break
		}
	}
	fmt.Fprintf(out, "args=%v\n", helperArgs)

	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		fmt.Fprintf(out, "pager: %s\n", scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(os.Stderr, "error reading stdin: %v", err)
		_ = out.Close()
		os.Exit(1)
	}
	if err := out.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "error closing helper output: %v", err)
		os.Exit(1)
	}
	os.Exit(0)
}
