//go:build !linux || server

package backend

type videoHTTPProxy struct{}

func (s *PlayerService) startVideoHTTPProxy() {}

func (s *PlayerService) stopVideoHTTPProxy() {}

func (s *PlayerService) videoProxyBaseURL() string { return "" }
