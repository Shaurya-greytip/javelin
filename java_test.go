package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestScanJavaFindsSourceRoots(t *testing.T) {
	root := writeTree(t, map[string]string{
		"a/src/main/java/com/x/A.java":       "package com.x;\nclass A {}",
		"a/src/main/java/com/x/build/B.java": "package com.x.build;\nclass B {}",
		"a/src/test/java/com/x/ATest.java":   "/* c */\npackage com.x;\nclass ATest {}",
		"b/src/C.java":                       "class C {}",
		"a/target/gen/com/x/G.java":          "package com.x;\nclass G {}",
		"a/build/gen/com/x/H.java":           "package com.x;\nclass H {}",
		"a/pom.xml":                          "<project/>",
	})
	files, roots := scanJava(root)
	if want := []string{"a/src/main/java", "a/src/test/java", "b/src"}; !reflect.DeepEqual(roots, want) {
		t.Errorf("roots = %v, want %v", roots, want)
	}
	if len(files) != 5 {
		t.Errorf("got %d files, want 4 sources and a pom: %v", len(files), files)
	}
	if !hasBuildFile(root) {
		t.Error("nested pom.xml not found")
	}
}

func TestGradleJDKSelection(t *testing.T) {
	root := writeTree(t, map[string]string{
		"build.gradle": "",
		"gradle/wrapper/gradle-wrapper.properties": "distributionUrl=https\\://services.gradle.org/distributions/gradle-7.6.3-bin.zip\n",
	})
	newer := []jdk{{"j23", 23}, {"j21", 21}}
	if got := gradleJDK(root, newer); got != "" {
		t.Errorf("Gradle 7.6 given %s, but it cannot run on Java 21 or 23", got)
	}
	if why := gradleBlocked(root, newer); !strings.Contains(why, "Java 19 or older") {
		t.Errorf("gradleBlocked = %q", why)
	}
	with17 := append(newer, jdk{"j17", 17})
	if got := gradleJDK(root, with17); got != "j17" {
		t.Errorf("gradleJDK = %q, want j17", got)
	}
	if why := gradleBlocked(root, with17); why != "" {
		t.Errorf("blocked despite JDK 17: %s", why)
	}
	for _, c := range []struct{ major, minor, java int }{{8, 12, 23}, {8, 14, 24}, {7, 6, 19}, {9, 0, 24}, {6, 9, 15}, {4, 10, 8}} {
		if got := gradleMaxJava(c.major, c.minor); got != c.java {
			t.Errorf("gradleMaxJava(%d.%d) = %d, want %d", c.major, c.minor, got, c.java)
		}
	}
}

func TestJDTPath(t *testing.T) {
	got, err := jdtPath("jdt://contents/spring-web-6.jar/org.springframework.web/Foo.class?=x/%5C/a%3Cb")
	if err != nil || !strings.HasSuffix(filepath.ToSlash(got), "/library/spring-web-6.jar/org.springframework.web/Foo.java") {
		t.Errorf("jdtPath = %q, %v", got, err)
	}
	for _, bad := range []string{"jdt://contents/../../etc/x.class", "jdt://contents/a/%2e%2e/%2e%2e/x.class", "jdt://contents/x"} {
		if p, err := jdtPath(bad); err == nil {
			t.Errorf("jdtPath(%q) = %q, want an error", bad, p)
		}
	}
}

func TestOpenLibraryRefusesUnknownURI(t *testing.T) {
	m := newLSPManager(t.TempDir(), false)
	if _, _, err := m.OpenLibrary(t.Context(), "jdt://contents/a.jar/p/X.class"); err == nil {
		t.Error("opened a class no server named")
	}
}

func TestSourceOnlyNoteIsOneShortLine(t *testing.T) {
	n := sourceOnlyNote("The supplied phased action failed with an exception.\nA problem occurred configuring root project.\n" + strings.Repeat("x", 900))
	if strings.Contains(n, "\n") || !strings.Contains(n, "A problem occurred") || len(n) > 600 {
		t.Errorf("note = %q", n)
	}
}

func TestDeclarationLine(t *testing.T) {
	src := "/*\n * class Foo is great\n */\npackage p;\npublic @interface Foo {\n  class Bar {}\n}\n"
	if got := declarationLine(src, "Foo"); got != 5 {
		t.Errorf("Foo on line %d, want 5", got)
	}
	if got := declarationLine(src, "Foo$Bar"); got != 6 {
		t.Errorf("Foo$Bar on line %d, want 6", got)
	}
	if got := declarationLine(src, "Nope"); got != 1 {
		t.Errorf("missing type on line %d, want 1", got)
	}
}

func TestSourceProjectStaysOutOfTheRepository(t *testing.T) {
	root := writeTree(t, map[string]string{"a & b/src/A.java": "class A {}"})
	dir := t.TempDir()
	_, roots := scanJava(root)
	if err := writeSourceProject(dir, root, roots); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".project"))
	if err != nil || !strings.Contains(string(data), "a &amp; b/src</location>") {
		t.Errorf(".project = %s, %v", data, err)
	}
	if exists(root, ".project") || exists(root, ".classpath") {
		t.Error("wrote project files into the repository")
	}
}

func TestImportFailureIsRememberedPerBuild(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	files := map[string]int64{"/r/pom.xml": 1, "/r/A.java": 1}
	rememberFailure("/r", files, "why")
	files["/r/A.java"] = 2
	if got := recallFailure("/r", files); got != "why" {
		t.Errorf("after a source edit: %q, want it remembered", got)
	}
	files["/r/pom.xml"] = 2
	if got := recallFailure("/r", files); got != "" {
		t.Errorf("after a build edit: %q, want a fresh try", got)
	}
}

func TestWordAt(t *testing.T) {
	if got := wordAt("  svc.place(x)", 8); got != "place" {
		t.Errorf("wordAt = %q", got)
	}
	if got := bareName("com.x.Foo<T>"); got != "Foo" {
		t.Errorf("bareName = %q", got)
	}
}
