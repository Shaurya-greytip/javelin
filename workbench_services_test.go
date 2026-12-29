package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestParseServices(t *testing.T) {
	brew, err := parseBrew([]byte(`[{"name":"redis","status":"none"},{"name":"postgresql@17","status":"started"},{"name":"nginx","status":"error","exit_code":78}]`))
	if err != nil || len(brew) != 3 || brew[0].State != "stopped" || brew[1].State != "running" || brew[2].State != "failed" || !strings.Contains(brew[2].Detail, "78") {
		t.Errorf("brew: %+v, %v", brew, err)
	}
	if none, err := parseBrew(nil); err != nil || none == nil || len(none) != 0 {
		t.Errorf("no services: %v, %v", none, err)
	}
	got := parseDocker([]byte(`{"ID":"b1","Names":"shop-db-1","Image":"postgres:16","State":"running","Status":"Up 2 hours","Ports":"0.0.0.0:5433->5432/tcp, [::]:5433->5432/tcp, 9000/tcp","Labels":"a=b,com.docker.compose.project=shop"}
{"ID":"a1","Names":"redis","Image":"redis","State":"exited","Status":"Exited (0) 3 days ago","Ports":"","Labels":""}
`))
	want := []wbService{
		{ID: "a1", Name: "redis", State: "stopped", Detail: "redis · Exited (0) 3 days ago"},
		{ID: "b1", Name: "shop-db-1", State: "running", Detail: "postgres:16 · Up 2 hours", Ports: []int{5433}, Group: "shop"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("docker:\n%+v\nwant\n%+v", got, want)
	}
}

func TestServiceArgsOnlyKnownServices(t *testing.T) {
	list := wbServiceSource{Source: "docker", Items: []wbService{{ID: "a1"}, {ID: "b1"}}}
	if got, err := serviceArgs(list, "stop", []string{"a1", "b1"}); err != nil || !reflect.DeepEqual(got, [][]string{{"stop", "a1", "b1"}}) {
		t.Errorf("docker stop: %v, %v", got, err)
	}
	for _, bad := range []struct {
		action string
		ids    []string
	}{{"rm", []string{"a1"}}, {"stop", nil}, {"stop", []string{"zz"}}, {"stop", []string{"a1", "--all"}}} {
		if got, err := serviceArgs(list, bad.action, bad.ids); err == nil {
			t.Errorf("%v was allowed: %v", bad, got)
		}
	}
	list.Source = "brew"
	if got, _ := serviceArgs(list, "restart", []string{"a1"}); !reflect.DeepEqual(got, [][]string{{"services", "restart", "a1"}}) {
		t.Errorf("brew restart: %v", got)
	}
}

func TestDockerThroughItsCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	dir := writeTree(t, map[string]string{"docker": `#!/bin/sh
echo "$@" >> "$(dirname "$0")/calls"
[ -f "$(dirname "$0")/off" ] && { echo "Cannot connect to the Docker daemon at unix:///x. Is the docker daemon running?" >&2; exit 1; }
case "$1" in
ps) echo '{"ID":"a1","Names":"db","Image":"pg","State":"exited","Status":"Exited"}';;
logs) echo out; echo err >&2;;
esac
`})
	os.Chmod(filepath.Join(dir, "docker"), 0o755)
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	ctx := context.Background()
	list, err := listService(ctx, "docker")
	if err != nil || list.Note != "" || len(list.Items) != 1 {
		t.Fatalf("list: %+v, %v", list, err)
	}
	if text, err := serviceLog(ctx, list, "a1"); err != nil || text != "out\nerr\n" {
		t.Errorf("log: %q, %v", text, err)
	}
	os.WriteFile(filepath.Join(dir, "off"), nil, 0o644)
	if list, _ := listService(ctx, "docker"); list.Note != "Docker is not running." || list.Items == nil {
		t.Errorf("engine off: %+v", list)
	}
}
