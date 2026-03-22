package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	internaltorrent "torrent-stream/internal/torrent"
)

// --- stub client ---

type stubClient struct {
	torrents map[string]*internaltorrent.ActiveTorrent
	addErr   error
}

func newStubClient() *stubClient {
	return &stubClient{torrents: make(map[string]*internaltorrent.ActiveTorrent)}
}

func (c *stubClient) AddMagnet(_ string) (*internaltorrent.ActiveTorrent, error) {
	if c.addErr != nil {
		return nil, c.addErr
	}
	at := internaltorrent.NewTestTorrent("abc123", time.Now())
	c.torrents[at.ID] = at
	return at, nil
}

func (c *stubClient) Get(id string) (*internaltorrent.ActiveTorrent, bool) {
	at, ok := c.torrents[id]
	return at, ok
}

func (c *stubClient) List() []*internaltorrent.ActiveTorrent {
	result := make([]*internaltorrent.ActiveTorrent, 0, len(c.torrents))
	for _, at := range c.torrents {
		result = append(result, at)
	}
	return result
}

func (c *stubClient) Remove(id string) error {
	if _, ok := c.torrents[id]; !ok {
		return fmt.Errorf("not found")
	}
	delete(c.torrents, id)
	return nil
}

// --- suite ---

type HandlerSuite struct {
	suite.Suite
	client  *stubClient
	handler *Handler
	mux     *http.ServeMux
}

func (s *HandlerSuite) SetupTest() {
	s.client = newStubClient()
	s.handler = NewHandler(s.client)
	s.mux = http.NewServeMux()
	s.handler.RegisterRoutes(s.mux)
}

func (s *HandlerSuite) TestListTorrents_EmptyReturnsEmptyArray() {
	req := httptest.NewRequest(http.MethodGet, "/api/torrents", nil)
	w := httptest.NewRecorder()

	s.mux.ServeHTTP(w, req)

	s.Equal(http.StatusOK, w.Code)
	var result []torrentResponse
	s.Require().NoError(json.NewDecoder(w.Body).Decode(&result))
	s.Empty(result)
}

func (s *HandlerSuite) TestAddTorrent_MissingMagnetReturnsBadRequest() {
	body := bytes.NewBufferString(`{}`)
	req := httptest.NewRequest(http.MethodPost, "/api/torrents", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	s.mux.ServeHTTP(w, req)

	s.Equal(http.StatusBadRequest, w.Code)
}

func (s *HandlerSuite) TestAddTorrent_InvalidBodyReturnsBadRequest() {
	body := bytes.NewBufferString(`not json`)
	req := httptest.NewRequest(http.MethodPost, "/api/torrents", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	s.mux.ServeHTTP(w, req)

	s.Equal(http.StatusBadRequest, w.Code)
}

func (s *HandlerSuite) TestGetTorrent_NotFoundReturns404() {
	req := httptest.NewRequest(http.MethodGet, "/api/torrents/nonexistent", nil)
	w := httptest.NewRecorder()

	s.mux.ServeHTTP(w, req)

	s.Equal(http.StatusNotFound, w.Code)
}

func (s *HandlerSuite) TestDeleteTorrent_NotFoundReturns404() {
	req := httptest.NewRequest(http.MethodDelete, "/api/torrents/nonexistent", nil)
	w := httptest.NewRecorder()

	s.mux.ServeHTTP(w, req)

	s.Equal(http.StatusNotFound, w.Code)
}

func TestHandlerSuite(t *testing.T) {
	suite.Run(t, new(HandlerSuite))
}
