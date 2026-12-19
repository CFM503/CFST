package tunnel

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

type countedEdge struct {
	net.Conn
	s *Session
}

func (c countedEdge) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.s.download.Add(int64(n))
	return n, err
}

func (c countedEdge) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.s.upload.Add(int64(n))
	return n, err
}

func (s *Session) serve(listener net.Listener, address string) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		client, err := listener.Accept()
		if err != nil {
			s.cancel(fmt.Errorf("GoWay relay stopped: %w", err))
			return
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.forward(client, address)
		}()
	}
}

func (s *Session) forward(client net.Conn, address string) {
	defer client.Close()
	stopClient := context.AfterFunc(s.ctx, func() { client.Close() })
	defer stopClient()

	// Never forward an empty startup connectivity probe to the edge.
	var first [4096]byte
	client.SetReadDeadline(time.Now().Add(s.timeout))
	n, err := client.Read(first[:])
	if n == 0 || err != nil {
		return
	}
	client.SetReadDeadline(time.Time{})

	d := net.Dialer{Timeout: s.timeout}
	raw, err := d.DialContext(s.ctx, "tcp", address)
	if err != nil {
		s.cancel(fmt.Errorf("connect to GoWay edge: %w", err))
		return
	}
	stopEdge := context.AfterFunc(s.ctx, func() { raw.Close() })
	defer stopEdge()
	edge := countedEdge{raw, s}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := io.Copy(edge, io.MultiReader(bytes.NewReader(first[:n]), client))
		if err != nil {
			raw.Close()
			return
		}
		raw.(*net.TCPConn).CloseWrite()
	}()
	io.Copy(client, edge)
	raw.Close()
	client.Close()
	<-done
}
