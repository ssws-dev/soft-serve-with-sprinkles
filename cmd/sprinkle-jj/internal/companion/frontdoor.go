package companion

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
)

var refused = map[string]bool{
	"RegisterProject": true, "RegisterRepository": true, "DeleteRepository": true, "DeleteWorkspace": true,
}

const maxFirstMessage = 64 << 20

func scopeOf(path string, msg []byte) (ids []string, method string, err error) {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) != 2 {
		return nil, "", errors.New("not a gRPC path")
	}
	d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(parts[0]))
	if err != nil {
		return nil, parts[1], fmt.Errorf("unknown service %s", parts[0])
	}
	svc, ok := d.(protoreflect.ServiceDescriptor)
	if !ok {
		return nil, parts[1], fmt.Errorf("%s is not a service", parts[0])
	}
	m := svc.Methods().ByName(protoreflect.Name(parts[1]))
	if m == nil {
		return nil, parts[1], fmt.Errorf("unknown method %s", parts[1])
	}
	in := dynamicpb.NewMessage(m.Input())
	if err := proto.Unmarshal(msg, in); err != nil {
		return nil, parts[1], fmt.Errorf("undecodable request: %v", err)
	}
	return scopeIDs(in, 1), parts[1], nil
}

func scopeIDs(m protoreflect.Message, depth int) (ids []string) {
	fields := m.Descriptor().Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		switch {
		case fd.Kind() == protoreflect.StringKind && !fd.IsList() && (fd.Name() == "project_id" || fd.Name() == "repo_id"):
			if v := m.Get(fd).String(); v != "" {
				ids = append(ids, v)
			}
		case fd.Kind() == protoreflect.MessageKind && !fd.IsList() && !fd.IsMap() && depth > 0 && m.Has(fd):
			ids = append(ids, scopeIDs(m.Get(fd).Message(), depth-1)...)
		}
	}
	return ids
}

// owner maps a project or repository ID to its forge repository and, for a
// repository, the user it belongs to.
func (s *Service) owner(id string) (forgeRepo, user string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name, rs := range s.repos {
		if rs.Project == id {
			return name, "", true
		}
		for u, ur := range rs.Users {
			if ur.Repo == id {
				return name, u, true
			}
		}
	}
	return "", "", false
}

func deny(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/grpc")
	w.Header().Set("Grpc-Status", fmt.Sprint(code))
	w.Header().Set("Grpc-Message", msg)
	w.WriteHeader(http.StatusOK)
}

func (s *Service) grpc(w http.ResponseWriter, r *http.Request) {
	{
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		user := s.whoami(token)
		if user == "" {
			log.Printf("DENY unauthenticated %s", r.URL.Path)
			deny(w, 16, "unauthenticated")
			return
		}
		var head [5]byte
		if _, err := io.ReadFull(r.Body, head[:]); err != nil {
			deny(w, 3, "empty request")
			return
		}
		n := binary.BigEndian.Uint32(head[1:])
		if head[0] != 0 || n > maxFirstMessage {
			deny(w, 12, "compressed or oversized first message")
			return
		}
		msg := make([]byte, n)
		if _, err := io.ReadFull(r.Body, msg); err != nil {
			deny(w, 3, "short request")
			return
		}
		ids, method, err := scopeOf(r.URL.Path, msg)
		if err != nil || refused[method] || len(ids) == 0 {
			log.Printf("DENY %s %s: unknown, refused or unscoped (%v)", user, r.URL.Path, err)
			deny(w, 5, "not found")
			return
		}
		for _, id := range ids {
			forgeRepo, owner, ok := s.owner(id)
			if !ok || (owner != "" && owner != user) || !s.canWrite(token, forgeRepo) {
				log.Printf("DENY %s %s %s", user, method, id)
				deny(w, 5, "not found")
				return
			}
		}
		s.sawToken(user, token)
		r.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(head[:]), bytes.NewReader(msg), r.Body), r.Body}
		r.Header.Set("Authorization", "Bearer "+s.upToken)
		s.proxy.ServeHTTP(w, r)
	}
}
