package changelog

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

func checkLinks(s string) error {
	headers := regexp.MustCompile(`(?m)^## (.*)$`).FindAllStringSubmatch(s, -1)
	if len(headers) < 2 || headers[0][1] != "[Unreleased]" {
		return fmt.Errorf("expected Unreleased followed by at least one version")
	}
	head := regexp.MustCompile(`^\[(\d+\.\d+\.\d+)\] - \d{4}-\d{2}-\d{2}$`)
	end := "HEAD"
	label := "Unreleased"
	const prefix = "https://github.com/kjanat/wacogo/compare/"
	for _, h := range headers[1:] {
		match := head.FindStringSubmatch(h[1])
		if match == nil {
			return fmt.Errorf("invalid release heading %q", h[1])
		}
		start := "v" + match[1]
		want := "[" + label + "]: " + prefix + start + "..." + end
		if !hasOnly(s, label, want) {
			return fmt.Errorf("expected exactly one link %q", want)
		}
		end, label = start, match[1]
	}
	// The oldest heading predates the linked history.
	if label == "0.3.9" && !hasOnly(s, label, "[0.3.9]: "+prefix+"v0.3.8...v0.3.9") {
		return fmt.Errorf("missing original comparison")
	}
	return nil
}

func hasOnly(s, label, want string) bool {
	count := 0
	for line := range strings.SplitSeq(s, "\n") {
		if strings.HasPrefix(line, "["+label+"]:") {
			if line != want {
				return false
			}
			count++
		}
	}
	return count == 1
}

func TestChangelog(t *testing.T) {
	b, err := os.ReadFile("../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(b), "\r\n", "\n")
	if err := checkLinks(s); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(s, "...HEAD", "...wrong", 1), strings.Replace(s, "## [Unreleased]", "## [Unreleased]\n\n## [999.0.0] - 2099-01-01", 1), s + "\n[Unreleased]: stale"} {
		if checkLinks(bad) == nil {
			t.Error("accepted a stale or duplicate comparison")
		}
	}
}
