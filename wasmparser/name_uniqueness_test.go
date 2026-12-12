package wasmparser

import "testing"

func TestStronglyUniqueNameKeyFollowsTextMdExamples(t *testing.T) {
	unique := []string{
		"foo", "foo-bar", "[constructor]foo", "[method]foo.bar", "[static]foo.baz",
		"foo:bar/baz", "[get]prop", "[set]prop", "[method][get]foo.prop",
		"[method][set]foo.prop", "[static][get]foo.prop-2", "[static][set]foo.prop-2",
		"[method]foo.get-prop", "[method]foo.set-prop",
	}
	seen := make(map[string]string)
	for _, name := range unique {
		key := stronglyUniqueNameKey(name)
		if prev, ok := seen[key]; ok {
			t.Errorf("%q and %q share key %q", prev, name, key)
		}
		seen[key] = name
	}

	conflicts := map[string][]string{
		"foo":                   {"FOO", "[method]foo.foo", "[get]foo", "[method][get]foo.foo"},
		"foo-bar":               {"foo-BAR", "foobar", "foob-ar", "[static]foobar.FOOBAR", "[static]foo-BAR.FOO-bar"},
		"[constructor]foo":      {"[constructor]FOO"},
		"[method]foo.bar":       {"[method]foo.BAR", "[static]foo.bar"},
		"[static]foo.baz":       {"[method]foo.baz"},
		"foo:bar/baz":           {"foo:bar/BAZ"},
		"[get]prop":             {"prop"},
		"[set]prop":             {"[set]PROP"},
		"[method][get]foo.prop": {"[method]foo.prop", "[static]foo.PROP", "[method][get]foo.PROP", "[static][get]foo.prop"},
		"[method][set]foo.prop": {"[method][set]foo.PROP", "[static][set]foo.prop"},
	}
	for existing, names := range conflicts {
		want := stronglyUniqueNameKey(existing)
		for _, name := range names {
			if got := stronglyUniqueNameKey(name); got != want {
				t.Errorf("key(%q) = %q, want %q from %q", name, got, want, existing)
			}
		}
	}
}

func TestImportNameKeyComparesLocatorNamesAsWritten(t *testing.T) {
	for _, name := range []string{"url=<https://a.example/A>", "integrity=<sha256-AB>", "locked-dep=<a:b>", "unlocked-dep=<a:b@{>=1.0.0}>"} {
		if got := importNameKey(name); got != name {
			t.Errorf("importNameKey(%q) = %q", name, got)
		}
	}
}
