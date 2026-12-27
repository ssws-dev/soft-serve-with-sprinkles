# jj-server's protocol, in Go

`proto/` holds three `.proto` files copied from
[jj-vcs/jj-server](https://github.com/jj-vcs/jj-server) at commit `44ce9be`:
the backend (commits, trees, files), the operation store, and workspaces.
They are Apache-2.0; the license is in `proto/LICENSE.jj-server`. The rest of
this repository is MIT.

The `.pb.go` files are generated from them and checked in, so building
needs no protoc. To regenerate after updating the `.proto` files, with
`protoc`, `protoc-gen-go` and `protoc-gen-go-grpc` on your path:

```sh
cd cmd/sprinkle-jj/internal/pb
P='ssws.dev/soft/cmd/sprinkle-jj/internal/pb;pb'
M="Mbackend.proto=$P,Mop_store.proto=$P,Mworkspace.proto=$P"
protoc -I proto \
  --go_out=. --go_opt=paths=source_relative --go_opt="$M" \
  --go-grpc_out=. --go-grpc_opt=paths=source_relative --go-grpc_opt="$M" \
  backend.proto op_store.proto workspace.proto
```

jj-server's protocol has no stability promise yet, so an update here goes
together with updating the server and client binaries.
