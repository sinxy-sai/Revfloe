package vcs

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Read declarative cases from an upstream Git checkout as data. No shell,
// evaluation or execution of test-lib.sh is needed. Unknown rows fail loudly.
func TestUpstreamRefVectors(t *testing.T) {
	dir := os.Getenv("REVFLOE_GIT_TEST_DIR")
	if dir == "" {
		t.Skip("set REVFLOE_GIT_TEST_DIR to Git's t directory")
	}
	f, e := os.Open(filepath.Join(dir, "t1402-check-ref-format.sh"))
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	row := regexp.MustCompile(`^(in)?valid_ref(_normalized)? (?:!MINGW )?(?:'([^']*)'|"\$ref"|"\$\(printf '([^']+)'\)")(?: '?([^']+)'?)?$`)
	sc := bufio.NewScanner(f)
	ref := ""
	total := 0
	dir = lab(t)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "ref='") {
			ref = strings.TrimSuffix(line[5:], "'")
			continue
		}
		if !strings.HasPrefix(line, "valid_ref ") && !strings.HasPrefix(line, "invalid_ref ") && !strings.HasPrefix(line, "valid_ref_normalized ") && !strings.HasPrefix(line, "invalid_ref_normalized ") {
			continue
		}
		match := row.FindStringSubmatch(line)
		if match == nil {
			t.Errorf("unrecognized test row %q", line)
			continue
		}
		name := match[3]
		if strings.Contains(line, "\"$ref\"") {
			name = ref
		} else if match[4] != "" {
			name, e = strconv.Unquote("\"" + match[4] + "\"")
			if e != nil {
				t.Fatal(e)
			}
		}
		args := []string{"-C", dir, "check-ref-format"}
		if match[2] != "" {
			args = append(args, "--normalize")
		} else {
			args = append(args, strings.Fields(match[5])...)
		}
		var b strings.Builder
		e = Run(append(args, name), &b)
		if (e == nil) != (match[1] == "") || match[2] != "" && e == nil && b.String() != match[5]+"\n" {
			t.Errorf("%s produced %q, %v", line, b.String(), e)
		}
		total++
	}
	if e = sc.Err(); e != nil {
		t.Fatal(e)
	}
	if total == 0 {
		t.Fatal("no upstream test cases")
	}
	t.Logf("evaluated %d upstream Git t1402 reference name cases", total)
}

func TestRefSyntaxAndPreviousBranch(t *testing.T) {
	_, d := projectFixture(t)
	runAt(t, d, "switch", "-c", "topic")
	compareCommands(t, d, "check-ref-format --branch @{-1}", "check-ref-format --normalize refs///heads/name", "check-ref-format --refspec-pattern refs/heads/*", "check-ref-format --allow-onelevel main")
	reject(t, d, "check-ref-format", "refs/heads/a.lock/b")
	reject(t, d, "check-ref-format", "--refspec-pattern", "refs/*/*")
}
