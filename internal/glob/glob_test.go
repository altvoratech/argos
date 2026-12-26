package glob

import "testing"

func TestMatch(t *testing.T) {
	for _, tc := range []struct {
		pattern, path string
		want          bool
	}{
		{"*.sql", "db/migrations/1.sql", true},
		{"*.sql", "1.sql", true},
		{"*.sql", "1.sql.ts", false},
		{"src/*.ts", "src/a.ts", true},
		{"src/*.ts", "src/deep/a.ts", false},
		{"src/**/*.ts", "src/a.ts", true},
		{"src/**/*.ts", "src/deep/er/a.ts", true},
		{"src/**", "src/deep/a", true},
		{"src/**", "srcs/a", false},
		{"a.b/c", "aXb/c", false},
		{"**/tests/**", "tests/a", true},
		{"app/[locale]/[...rest]/*.tsx", "app/[locale]/[...rest]/page.tsx", true},
		{"app/[locale]/**", "app/l/page.tsx", false},
	} {
		set, err := Compile([]string{tc.pattern})
		if err != nil {
			t.Fatal(err)
		}
		if set.Match(tc.path) != tc.want {
			t.Errorf("%s with %s: want %v", tc.pattern, tc.path, tc.want)
		}
	}
	// Syntax of other tools must not be taken as a literal name and never match.
	for _, bad := range []string{"", "/src", "./src/*", "src/", "*.{ts,tsx}", "!a", "[ab].ts"} {
		if _, err := Compile([]string{bad}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
