package headless

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func TestSVNNetworkCommitReceiptAfterClientDisconnect(t *testing.T) {
	requireSVNFixture(t, "svn", "svnadmin", "svnserve")
	if runtime.GOOS == "windows" {
		t.Skip("the fixture uses a POSIX SVN hook")
	}
	f := createSVNFixture(t)
	f.write(t, "repository/conf/svnserve.conf", "[general]\nanon-access = write\n")
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := socket.Addr().String()
	_, port, _ := net.SplitHostPort(address)
	_ = socket.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	serverCtx, stopServer := context.WithCancel(ctx)
	defer stopServer()
	server := exec.CommandContext(serverCtx, "svnserve", "--daemon", "--foreground", "--threads",
		"--listen-host", "127.0.0.1", "--listen-port", port, "--root", f.dir)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		_ = server.Wait()
	}()
	defer func() {
		stopServer()
		<-serverDone
	}()
	waitSVNFixture(t, ctx, func() bool {
		connection, err := net.DialTimeout("tcp4", address, 80*time.Millisecond)
		if err != nil {
			return false
		}
		_ = connection.Close()
		return true
	})
	f.svn(t, f.dir, "checkout", "svn://"+address+"/repository/trunk", "network")
	host, _ := startTestMCP(t, ctx, t.TempDir())
	workspace := addTestWorkspace(t, ctx, host, "Network SVN", f.dir)
	roots, err := host.Roots(ctx, workspace)
	if err != nil || len(roots) != 1 {
		t.Fatalf("fixture roots: %+v, %v", roots, err)
	}
	svn := gitproject.Client{Connection: host, Workspace: workspace, Backend: gitproject.SVN}
	project := f.register(t, ctx, svn, roots[0].ID, "network")
	f.write(t, "network/trees/oak.txt", "network edit\n")
	targets := []sdk.SvnTarget{{Path: "trees/oak.txt"}}
	review, err := svn.PrepareSVNCommit(ctx, project.ID, targets)
	if err != nil {
		t.Fatal(err)
	}
	hook := `#!/bin/sh
touch "$1/hooks/admitted"
attempt=0
while test ! -f "$1/hooks/release" && test "$attempt" -lt 100; do
  sleep 0.05
  attempt=$((attempt + 1))
done
test -f "$1/hooks/release"
`
	if err := os.WriteFile(filepath.Join(f.repository, "hooks/pre-commit"), []byte(hook), 0o700); err != nil {
		t.Fatal(err)
	}
	const request = "network-commit"
	requestCtx, disconnect := context.WithCancel(ctx)
	defer disconnect()
	returned := make(chan error, 1)
	go func() {
		_, err := svn.CommitSVN(requestCtx, request, project.ID, review.Revision, "Network commit", targets)
		returned <- err
	}()
	waitSVNFixture(t, ctx, func() bool {
		_, err := os.Stat(filepath.Join(f.repository, "hooks/admitted"))
		return err == nil
	})
	disconnect()
	if err := <-returned; !errors.Is(err, context.Canceled) {
		t.Fatalf("MCP client did not disconnect from the pending operation: %v", err)
	}
	f.write(t, "repository/hooks/release", "")
	var outcome library.CommandReceipt
	waitSVNFixture(t, ctx, func() bool {
		err := host.CallTool(ctx, "gasset.framework.operation.get", workspace, map[string]string{"request_id": request}, &outcome)
		return err == nil && outcome.State != "admitted"
	})
	if outcome.State != "completed" || outcome.Result["effects"] != "committed" || outcome.Result["revision"] == "" {
		t.Fatalf("accepted commit lost its revision: %+v", outcome)
	}
	f.write(t, "repository/conf/svnserve.conf", "[general]\nanon-access = none\n")
	if _, err := svn.History(ctx, project.ID, "", nil); err == nil || err.Error() != "svn_authentication" {
		t.Fatalf("missing SVN authentication was not reported: %v", err)
	}
	stopServer()
	<-serverDone
	if _, err := svn.History(ctx, project.ID, "", nil); err == nil || err.Error() != "svn_unreachable" {
		t.Fatalf("unreachable repository was not reported: %v", err)
	}
	f.status(t, ctx, svn, project.ID)
}

func waitSVNFixture(t *testing.T, parent context.Context, ready func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 7*time.Second)
	defer cancel()
	timer := time.NewTicker(35 * time.Millisecond)
	defer timer.Stop()
	for !ready() {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-timer.C:
		}
	}
}
