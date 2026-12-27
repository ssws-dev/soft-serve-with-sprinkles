package jjtest

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/pb"
)

// Server is a fake jj-server. Its commits, trees and files are those of a
// Git repository, served in jj-server's shape; what each jj repository shows
// (bookmarks, heads, working copies) is whatever the test last set.
type Server struct {
	pb.UnimplementedBackendServiceServer
	pb.UnimplementedOpStoreServiceServer
	pb.UnimplementedWorkspaceServiceServer

	// URL is the server's address, http://host:port.
	URL string
	// TreePage, when not zero, is how many tree entries one page holds.
	TreePage int

	gitDir string

	mu         sync.Mutex
	n          uint64
	heads      map[string][][]byte // repo -> operation heads
	ops        map[string]*pb.Operation
	views      map[string]*pb.View
	conflicted map[string]bool
	signed     map[string]bool
	calls      []Call
}

// Call is one call the server received.
type Call struct{ Method, Authorization string }

// View is what a jj repository shows.
type View struct {
	// Bookmarks maps a name to its targets: one for an ordinary bookmark,
	// several for a conflicted one.
	Bookmarks map[string][]string
	// Heads are the visible heads.
	Heads []string
	// WorkingCopies maps a workspace name to the commit it sits on.
	WorkingCopies map[string]string
}

// StartServer starts a fake jj-server over the Git repository at gitDir.
func StartServer(t testing.TB, gitDir string) *Server {
	t.Helper()
	s := &Server{gitDir: gitDir, heads: map[string][][]byte{}, ops: map[string]*pb.Operation{},
		views: map[string]*pb.View{}, conflicted: map[string]bool{}, signed: map[string]bool{}}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer(
		grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
			s.record(ctx, info.FullMethod)
			return h(ctx, req)
		}),
		grpc.StreamInterceptor(func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, h grpc.StreamHandler) error {
			s.record(ss.Context(), info.FullMethod)
			return h(srv, ss)
		}),
	)
	pb.RegisterBackendServiceServer(g, s)
	pb.RegisterOpStoreServiceServer(g, s)
	pb.RegisterWorkspaceServiceServer(g, s)
	go g.Serve(lis) //nolint:errcheck
	t.Cleanup(g.Stop)
	s.URL = "http://" + lis.Addr().String()
	return s
}

func (s *Server) record(ctx context.Context, method string) {
	auth := ""
	if md, ok := metadata.FromIncomingContext(ctx); ok && len(md.Get("authorization")) > 0 {
		auth = md.Get("authorization")[0]
	}
	s.mu.Lock()
	s.calls = append(s.calls, Call{method, auth})
	s.mu.Unlock()
}

// Calls lists the calls received so far.
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Call(nil), s.calls...)
}

func (s *Server) nextID() []byte {
	s.n++
	id := make([]byte, 16)
	binary.BigEndian.PutUint64(id[8:], s.n)
	return id
}

func unhex(id string) []byte {
	b, err := hex.DecodeString(id)
	if err != nil {
		panic(err)
	}
	return b
}

// SetView makes a jj repository show v, as one new operation.
func (s *Server) SetView(repo string, v View) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heads[repo] = [][]byte{s.addOp(v)}
}

// Diverge gives a jj repository a second operation head, as two overlapping
// commands leave it until the next one merges them.
func (s *Server) Diverge(repo string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heads[repo] = append(s.heads[repo], s.addOp(View{}))
}

// addOp is called with s.mu held.
func (s *Server) addOp(v View) []byte {
	pv := &pb.View{LocalBookmarks: map[string]*pb.RefTarget{}, WcCommitIds: map[string][]byte{}}
	for _, h := range v.Heads {
		pv.HeadIds = append(pv.HeadIds, unhex(h))
	}
	for name, targets := range v.Bookmarks {
		t := &pb.RefTarget{}
		for _, id := range targets {
			t.Adds = append(t.Adds, &pb.RefTargetTerm{CommitId: unhex(id)})
		}
		for i := 1; i < len(targets); i++ {
			t.Removes = append(t.Removes, &pb.RefTargetTerm{CommitId: make([]byte, 20)})
		}
		pv.LocalBookmarks[name] = t
	}
	for ws, id := range v.WorkingCopies {
		pv.WcCommitIds[ws] = unhex(id)
	}
	viewID, opID := s.nextID(), s.nextID()
	s.views[string(viewID)] = pv
	s.ops[string(opID)] = &pb.Operation{ViewId: viewID}
	return opID
}

// MarkConflicted makes a commit come back as a conflicted one.
func (s *Server) MarkConflicted(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conflicted[id] = true
}

// MarkSigned makes a commit come back as a signed one.
func (s *Server) MarkSigned(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.signed[id] = true
}

// ---- the operation store ----

func (s *Server) GetOpHeads(_ context.Context, r *pb.GetOpHeadsRequest) (*pb.GetOpHeadsResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.heads[r.RepoId] == nil {
		s.heads[r.RepoId] = [][]byte{s.addOp(View{})}
	}
	return &pb.GetOpHeadsResponse{OpHeadIds: s.heads[r.RepoId]}, nil
}

func (s *Server) ReadOperation(_ context.Context, r *pb.ReadOperationRequest) (*pb.ReadOperationResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op := s.ops[string(r.OperationId)]
	if op == nil {
		return nil, status.Error(codes.NotFound, "no such operation")
	}
	return &pb.ReadOperationResponse{Operation: op}, nil
}

func (s *Server) ReadView(_ context.Context, r *pb.ReadViewRequest) (*pb.ReadViewResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.views[string(r.ViewId)]
	if v == nil {
		return nil, status.Error(codes.NotFound, "no such view")
	}
	return &pb.ReadViewResponse{ViewId: r.ViewId, View: v}, nil
}

// ---- the backend, out of Git ----

func (s *Server) git(args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"--git-dir", s.gitDir}, args...)...)
	cmd.Env = gitEnv()
	return cmd.Output()
}

var sigRe = regexp.MustCompile(`^(.*) <([^>]*)> (\d+) ([+-])(\d\d)(\d\d)$`)

func signature(line string) *pb.Signature {
	m := sigRe.FindStringSubmatch(line)
	if m == nil {
		return &pb.Signature{}
	}
	secs, _ := strconv.ParseInt(m[3], 10, 64)
	h, _ := strconv.Atoi(m[5])
	mins, _ := strconv.Atoi(m[6])
	off := int32(h*60 + mins)
	if m[4] == "-" {
		off = -off
	}
	return &pb.Signature{Name: m[1], Email: m[2], Timestamp: &pb.Timestamp{MillisSinceEpoch: secs * 1000, TzOffset: off}}
}

// changeID reads a change ID as jj writes it: hex digits 0..f as z..k.
func changeID(s string) []byte {
	const digits = "zyxwvutsrqponmlk"
	out := make([]byte, 0, len(s)/2)
	for i := 0; i+1 < len(s); i += 2 {
		out = append(out, byte(strings.IndexByte(digits, s[i])<<4|strings.IndexByte(digits, s[i+1])))
	}
	return out
}

// ReadCommit answers with a commit's fields. A commit jj made (its header
// ends in a change ID) comes without the raw Git object, as jj-server has
// it, so the reader must rebuild the object; any other commit comes with its
// raw object, as jj-server keeps it for imported Git commits.
func (s *Server) ReadCommit(_ context.Context, r *pb.ReadCommitRequest) (*pb.ReadCommitResponse, error) {
	id := hex.EncodeToString(r.CommitId)
	raw, err := s.git("cat-file", "commit", id)
	if err != nil {
		return nil, status.Error(codes.NotFound, "no such commit")
	}
	head, body, _ := strings.Cut(string(raw), "\n\n")
	c := &pb.Commit{CommitId: r.CommitId, Description: body}
	lines := strings.Split(head, "\n")
	for _, line := range lines {
		key, val, _ := strings.Cut(line, " ")
		switch key {
		case "tree":
			c.RootTreeId = [][]byte{unhex(val)}
		case "parent":
			c.ParentCommitIds = append(c.ParentCommitIds, unhex(val))
		case "author":
			c.Author = signature(val)
		case "committer":
			c.Committer = signature(val)
		case "change-id":
			c.ChangeId = changeID(val)
		}
	}
	if !strings.HasPrefix(lines[len(lines)-1], "change-id ") {
		c.RawGitCommit = raw
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conflicted[id] {
		c.RootTreeId = append(c.RootTreeId, c.RootTreeId[0], c.RootTreeId[0])
	}
	if s.signed[id] {
		c.SecureSig = &pb.SecureSig{}
	}
	return &pb.ReadCommitResponse{Commit: c}, nil
}

func (s *Server) ReadTree(_ context.Context, r *pb.ReadTreeRequest) (*pb.ReadTreeResponse, error) {
	out, err := s.git("ls-tree", "-z", hex.EncodeToString(r.TreeId))
	if err != nil {
		return nil, status.Error(codes.NotFound, "no such tree")
	}
	var entries []*pb.TreeEntry
	for _, rec := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		if rec == "" {
			continue
		}
		meta, name, _ := strings.Cut(rec, "\t")
		f := strings.Fields(meta)
		id := unhex(f[2])
		e := &pb.TreeEntry{Name: name, Value: &pb.TreeValue{}}
		switch f[0] {
		case "100644":
			e.Value.Value = &pb.TreeValue_File{File: &pb.File{Id: id}}
		case "100755":
			e.Value.Value = &pb.TreeValue_File{File: &pb.File{Id: id, Executable: true}}
		case "120000":
			e.Value.Value = &pb.TreeValue_SymlinkId{SymlinkId: id}
		case "040000":
			e.Value.Value = &pb.TreeValue_TreeId{TreeId: id}
		case "160000":
			e.Value.Value = &pb.TreeValue_GitSubmoduleId{GitSubmoduleId: id}
		default:
			return nil, status.Error(codes.Internal, "unexpected mode "+f[0])
		}
		entries = append(entries, e)
	}
	res := &pb.ReadTreeResponse{TreeId: r.TreeId}
	start := 0
	if r.PageToken != "" {
		start, _ = strconv.Atoi(r.PageToken)
	}
	end := len(entries)
	if s.TreePage > 0 && start+s.TreePage < end {
		end = start + s.TreePage
		res.NextPageToken = fmt.Sprint(end)
	}
	res.Entries = entries[start:end]
	return res, nil
}

func (s *Server) ReadFile(r *pb.ReadFileRequest, stream grpc.ServerStreamingServer[pb.ReadFileResponse]) error {
	data, err := s.git("cat-file", "blob", hex.EncodeToString(r.FileId))
	if err != nil {
		return status.Error(codes.NotFound, "no such file")
	}
	const chunk = 1000
	for len(data) > 0 {
		n := min(chunk, len(data))
		if err := stream.Send(&pb.ReadFileResponse{Chunk: data[:n]}); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func (s *Server) ReadSymlink(_ context.Context, r *pb.ReadSymlinkRequest) (*pb.ReadSymlinkResponse, error) {
	data, err := s.git("cat-file", "blob", hex.EncodeToString(r.SymlinkId))
	if err != nil {
		return nil, status.Error(codes.NotFound, "no such symlink")
	}
	return &pb.ReadSymlinkResponse{Target: string(data)}, nil
}

// ---- workspaces: enough for a call to get through ----

func (s *Server) UpdateWorkspace(context.Context, *pb.UpdateWorkspaceRequest) (*pb.UpdateWorkspaceResponse, error) {
	return &pb.UpdateWorkspaceResponse{}, nil
}
