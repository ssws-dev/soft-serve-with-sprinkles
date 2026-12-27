package companion

import (
	"bytes"
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	_ "google.golang.org/grpc/encoding/gzip" // so a test can send a compressed message
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/jjtest"
	"ssws.dev/soft/cmd/sprinkle-jj/internal/pb"
)

func unhexT(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// reached reports whether jj-server received a call of a method, and what
// credentials came with the last one.
func reached(s *jjtest.Server, method string) (n int, auth string) {
	for _, c := range s.Calls() {
		if strings.HasSuffix(c.Method, "/"+method) {
			n++
			auth = c.Authorization
		}
	}
	return n, auth
}

func TestFrontDoorLetsAUserIntoTheirOwnRepository(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	conn := w.conn()
	ops, be := pb.NewOpStoreServiceClient(conn), pb.NewBackendServiceClient(conn)
	before := len(w.jj.Calls())

	heads, err := ops.GetOpHeads(as(aliceToken), &pb.GetOpHeadsRequest{RepoId: alice.Repo})
	if err != nil || len(heads.OpHeadIds) != 1 {
		t.Fatalf("GetOpHeads on her own repository: %v %v", heads, err)
	}
	// jj-server saw its own token, never the user's.
	if n, auth := reached(w.jj, "GetOpHeads"); n == 0 || auth != "Bearer "+upToken {
		t.Errorf("jj-server got %d calls with credentials %q", n, auth)
	}
	for _, c := range w.jj.Calls()[before:] {
		if strings.Contains(c.Authorization, aliceToken) {
			t.Errorf("the user's token reached jj-server on %s", c.Method)
		}
	}

	// A call scoped to the project is open to her too, and the reply comes
	// back whole.
	c, err := be.ReadCommit(as(aliceToken), &pb.ReadCommitRequest{ProjectId: alice.Project, CommitId: unhexT(t, w.base)})
	if err != nil || !bytes.Equal(c.Commit.CommitId, unhexT(t, w.base)) {
		t.Fatalf("ReadCommit in her project: %v %v", c, err)
	}
	// So is a call whose repository ID is one level down in the request.
	ws := pb.NewWorkspaceServiceClient(conn)
	if _, err := ws.UpdateWorkspace(as(aliceToken), &pb.UpdateWorkspaceRequest{Workspace: &pb.WorkspaceState{RepoId: alice.Repo, WorkspaceName: "default"}}); err != nil {
		t.Errorf("UpdateWorkspace on her own repository: %v", err)
	}
}

func TestFrontDoorStreamsAFileThrough(t *testing.T) {
	w := newWorld(t)
	content := strings.Repeat("a line of a larger file\n", 400)
	w.work.Write("big.txt", content)
	w.work.Commit("a larger file")
	blob := w.work.Run(nil, "rev-parse", "HEAD:big.txt")
	alice := w.provision(aliceToken)

	stream, err := pb.NewBackendServiceClient(w.conn()).ReadFile(as(aliceToken), &pb.ReadFileRequest{ProjectId: alice.Project, FileId: unhexT(t, blob)})
	if err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	for {
		msg, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got.Write(msg.Chunk)
	}
	if got.String() != content {
		t.Errorf("got %d bytes, want %d", got.Len(), len(content))
	}
}

func TestFrontDoorRefusals(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	bob := w.provision(bobToken)
	conn := w.conn()
	ops, be, ws := pb.NewOpStoreServiceClient(conn), pb.NewBackendServiceClient(conn), pb.NewWorkspaceServiceClient(conn)
	before := len(w.jj.Calls())
	ptr := func(s string) *string { return &s }

	for _, c := range []struct {
		name string
		want codes.Code
		call func() error
	}{
		{"no token", codes.Unauthenticated, func() error {
			_, err := ops.GetOpHeads(as(""), &pb.GetOpHeadsRequest{RepoId: alice.Repo})
			return err
		}},
		{"a token the forge does not know", codes.Unauthenticated, func() error {
			_, err := ops.GetOpHeads(as("tok-nobody"), &pb.GetOpHeadsRequest{RepoId: alice.Repo})
			return err
		}},
		{"jj-server's own token, from outside", codes.Unauthenticated, func() error {
			_, err := ops.GetOpHeads(as(upToken), &pb.GetOpHeadsRequest{RepoId: alice.Repo})
			return err
		}},
		{"another user's repository", codes.NotFound, func() error {
			_, err := ops.GetOpHeads(as(aliceToken), &pb.GetOpHeadsRequest{RepoId: bob.Repo})
			return err
		}},
		{"another user's repository, one level down in the request", codes.NotFound, func() error {
			_, err := ws.UpdateWorkspace(as(aliceToken), &pb.UpdateWorkspaceRequest{Workspace: &pb.WorkspaceState{RepoId: bob.Repo}})
			return err
		}},
		{"a repository nobody has", codes.NotFound, func() error {
			_, err := ops.GetOpHeads(as(aliceToken), &pb.GetOpHeadsRequest{RepoId: "11111111-2222-4333-8444-555555555555"})
			return err
		}},
		{"a project, by someone who may only read the forge repository", codes.NotFound, func() error {
			_, err := be.ReadCommit(as(carolToken), &pb.ReadCommitRequest{ProjectId: alice.Project, CommitId: unhexT(t, w.base)})
			return err
		}},
		{"a repository, by the service's own forge token", codes.NotFound, func() error {
			_, err := ops.GetOpHeads(as(svcToken), &pb.GetOpHeadsRequest{RepoId: alice.Repo})
			return err
		}},
		{"a request that names no project or repository", codes.NotFound, func() error {
			_, err := ops.GetOpHeads(as(aliceToken), &pb.GetOpHeadsRequest{})
			return err
		}},
		{"registering a project", codes.NotFound, func() error {
			_, err := be.RegisterProject(as(aliceToken), &pb.RegisterProjectRequest{ProjectId: ptr(alice.Project)})
			return err
		}},
		{"registering a repository in her own project", codes.NotFound, func() error {
			_, err := be.RegisterRepository(as(aliceToken), &pb.RegisterRepositoryRequest{ProjectId: alice.Project})
			return err
		}},
		{"deleting her own repository", codes.NotFound, func() error {
			_, err := be.DeleteRepository(as(aliceToken), &pb.DeleteRepositoryRequest{RepoId: alice.Repo})
			return err
		}},
		{"deleting a workspace of her own repository", codes.NotFound, func() error {
			_, err := ws.DeleteWorkspace(as(aliceToken), &pb.DeleteWorkspaceRequest{RepoId: alice.Repo, WorkspaceName: "default"})
			return err
		}},
		{"a service the companion does not know", codes.NotFound, func() error {
			return conn.Invoke(as(aliceToken), "/jj_server.v1.AdminService/DropEverything", &pb.GetOpHeadsRequest{RepoId: alice.Repo}, &emptypb.Empty{})
		}},
		{"a method the service does not have", codes.NotFound, func() error {
			return conn.Invoke(as(aliceToken), "/jj_server.op_store.OpStoreService/Nope", &pb.GetOpHeadsRequest{RepoId: alice.Repo}, &emptypb.Empty{})
		}},
		{"a compressed first message", codes.Unimplemented, func() error {
			_, err := ops.GetOpHeads(as(aliceToken), &pb.GetOpHeadsRequest{RepoId: alice.Repo}, grpc.UseCompressor("gzip"))
			return err
		}},
	} {
		err := c.call()
		if status.Code(err) != c.want {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	// None of them got as far as jj-server.
	if got := w.jj.Calls()[before:]; len(got) != 0 {
		t.Errorf("refused calls reached jj-server: %v", got)
	}
}

// Losing the right to push on the forge closes the door, repository and all.
func TestFrontDoorFollowsTheForge(t *testing.T) {
	w := newWorld(t)
	alice := w.provision(aliceToken)
	ops := pb.NewOpStoreServiceClient(w.conn())
	if _, err := ops.GetOpHeads(as(aliceToken), &pb.GetOpHeadsRequest{RepoId: alice.Repo}); err != nil {
		t.Fatal(err)
	}
	w.forge.SetWriters(appRepo, "bob")
	w.forgetAnswers()
	if _, err := ops.GetOpHeads(as(aliceToken), &pb.GetOpHeadsRequest{RepoId: alice.Repo}); status.Code(err) != codes.NotFound {
		t.Errorf("after losing push access: %v, want NotFound", err)
	}
}

// A plain HTTP request to a gRPC path is not a way around the front door.
func TestGRPCPathWithoutGRPC(t *testing.T) {
	w := newWorld(t)
	before := len(w.jj.Calls())
	a := w.call(http.MethodPost, aliceToken, "/jj_server.op_store.OpStoreService/GetOpHeads")
	if a.Code != http.StatusNotFound || len(w.jj.Calls()) != before {
		t.Errorf("%d %s, jj-server calls %d", a.Code, a.Raw, len(w.jj.Calls())-before)
	}
}
