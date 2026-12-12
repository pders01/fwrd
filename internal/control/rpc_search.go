package control

import (
	"errors"
	"net"

	"github.com/pders01/fwrd/internal/ipc"
	"github.com/pders01/fwrd/internal/search"
)

type searchRequest struct {
	Query string `json:"query"`
	Limit int    `json:"limit"`
}

type remoteSearch struct {
	*search.Engine // in-article queries operate on the caller's snapshot
	client         *ipc.Client
}

func (r remoteSearch) Search(query string, limit int) ([]*search.Result, error) {
	var hits []*search.Result
	err := r.client.Call("Search", searchRequest{query, limit}, &hits)
	if errors.Is(err, ipc.ErrUnknownMethod) && limit > 0 {
		// Allow connecting to a pre-Search owner during a rolling upgrade.
		return r.Engine.Search(query, limit)
	}
	return hits, err
}

func (s *RPCServer) dispatchSearch(conn net.Conn, req *ipc.Request) {
	var p searchRequest
	if err := s.decodeParams(req, &p); err != nil || p.Limit < 1 || p.Limit > 100 || len(p.Query) > 1024 {
		s.writeError(conn, req.ID, ipc.CodeInvalidArg, "invalid search query or limit")
		return
	}
	hits, err := s.searcher.Search(p.Query, p.Limit)
	if err != nil {
		s.writeError(conn, req.ID, errorCode(err), err.Error())
		return
	}
	s.writeResult(conn, req.ID, hits)
}
