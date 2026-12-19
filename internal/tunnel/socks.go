package tunnel

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
)

// DialContext is suitable for http.Transport.DialContext. Hostnames are
// passed verbatim to the remote GoWay server for resolution.
func (s *Session) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, net.UnknownNetworkError(network)
	}
	if err := context.Cause(s.ctx); err != nil {
		return nil, err
	}
	req, err := socksRequest(address)
	if err != nil {
		return nil, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	conn, err := (&net.Dialer{}).DialContext(dialCtx, "tcp4", s.proxy)
	if err == nil {
		if err = socksHandshake(dialCtx, conn, req); err == nil {
			return conn, nil
		}
		conn.Close()
	}
	if cause := context.Cause(s.ctx); cause != nil {
		return nil, cause
	}
	return nil, fmt.Errorf("GoWay SOCKS5 CONNECT: %w", err)
}

func socksRequest(address string) ([]byte, error) {
	host, service, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(service, 10, 16)
	if err != nil || port == 0 || host == "" || len(host) > 255 {
		return nil, errors.New("invalid SOCKS5 destination")
	}
	req := []byte{5, 1, 0} // Version 5, CONNECT, reserved.
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			req = append(req, 1)
			req = append(req, v4...)
		} else {
			req = append(req, 4)
			req = append(req, ip...)
		}
	} else {
		req = append(req, 3, byte(len(host)))
		req = append(req, host...)
	}
	return binary.BigEndian.AppendUint16(req, uint16(port)), nil
}

// A nil request checks that the child speaks SOCKS5 without opening a
// stream to any destination. Never read ahead into application data.
func socksHandshake(ctx context.Context, conn net.Conn, req []byte) (err error) {
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer func() {
		if !stop() || ctx.Err() != nil {
			err = ctx.Err()
		}
	}()
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		return err
	}
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:2]); err != nil {
		return err
	}
	if header[0] != 5 || header[1] != 0 {
		return errors.New("SOCKS5 no-auth negotiation failed")
	}
	if req == nil {
		return nil
	}
	if _, err := conn.Write(req); err != nil {
		return err
	}
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return err
	}
	if header[0] != 5 || header[1] != 0 || header[2] != 0 {
		return fmt.Errorf("unexpected SOCKS5 CONNECT response (status %d)", header[1])
	}
	var size int64
	switch header[3] {
	case 1:
		size = net.IPv4len
	case 4:
		size = net.IPv6len
	case 3:
		if _, err := io.ReadFull(conn, header[:1]); err != nil {
			return err
		}
		size = int64(header[0])
	default:
		return errors.New("invalid SOCKS5 bound address type")
	}
	_, err = io.CopyN(io.Discard, conn, size+2)
	return err
}
