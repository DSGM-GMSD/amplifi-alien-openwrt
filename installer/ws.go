package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// Minimal WebSocket client with optional SecretStream caps=1 binary frames.
// Ported from alien_installer/vendor/alienroot/srp9016.py (WS class).

type wsConn struct {
	conn       net.Conn
	reader     *bufio.Reader
	timeout    time.Duration
	channel    *ssChannel
	fragOpcode int
	fragments  [][]byte
}

func marshalCompact(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func wsHandshake(conn net.Conn, host string, port int, path string, timeout time.Duration) (*wsConn, string, error) {
	_ = conn.SetDeadline(time.Now().Add(timeout))
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		return nil, "", err
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)
	req := fmt.Sprintf(
		"GET %s HTTP/1.1\r\nHost: %s:%d\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
			"Sec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Protocol: uh-ws-proto\r\n\r\n",
		path, host, port, key,
	)
	if _, err := conn.Write([]byte(req)); err != nil {
		return nil, "", err
	}
	reader := bufio.NewReader(conn)
	var head strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil, "", err
		}
		head.WriteString(line)
		if strings.HasSuffix(head.String(), "\r\n\r\n") {
			break
		}
		if head.Len() > 65536 {
			return nil, "", fmt.Errorf("HTTP header too large")
		}
	}
	_ = conn.SetDeadline(time.Time{})
	headStr := head.String()
	status := strings.SplitN(headStr, "\r\n", 2)[0]
	if !strings.Contains(" "+status+" ", " 101 ") {
		return nil, headStr, fmt.Errorf("WebSocket handshake failed: %q", status)
	}
	return &wsConn{conn: conn, reader: reader, timeout: timeout, fragOpcode: -1}, headStr, nil
}

func (w *wsConn) enableEncryption(key []byte) error {
	if w.channel != nil {
		return fmt.Errorf("encrypted channel is already active")
	}
	ch, err := newSSChannel(key)
	if err != nil {
		return err
	}
	w.channel = ch
	return nil
}

func (w *wsConn) sendFrame(opcode byte, payload []byte) error {
	header := make([]byte, 0, 14)
	header = append(header, 0x80|(opcode&0x0F))
	n := len(payload)
	switch {
	case n < 126:
		header = append(header, 0x80|byte(n))
	case n < 65536:
		header = append(header, 0x80|126)
		var b [2]byte
		binary.BigEndian.PutUint16(b[:], uint16(n))
		header = append(header, b[:]...)
	default:
		header = append(header, 0x80|127)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		header = append(header, b[:]...)
	}
	key := make([]byte, 4)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	header = append(header, key...)
	masked := make([]byte, n)
	for i := 0; i < n; i++ {
		masked[i] = payload[i] ^ key[i%4]
	}
	_ = w.conn.SetWriteDeadline(time.Now().Add(w.timeout))
	_, err := w.conn.Write(append(header, masked...))
	return err
}

func (w *wsConn) sendJSON(obj any) error {
	text, err := marshalCompact(obj)
	if err != nil {
		return err
	}
	if w.channel != nil {
		frame, err := w.channel.encryptFrame(text)
		if err != nil {
			return err
		}
		return w.sendFrame(2, frame)
	}
	return w.sendFrame(1, text)
}

func (w *wsConn) recvMessage() (byte, []byte, error) {
	for {
		hdr := make([]byte, 2)
		if _, err := io.ReadFull(w.reader, hdr); err != nil {
			return 0, nil, err
		}
		fin := hdr[0]&0x80 != 0
		opcode := hdr[0] & 0x0F
		masked := hdr[1]&0x80 != 0
		length := uint64(hdr[1] & 0x7F)
		switch length {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(w.reader, b[:]); err != nil {
				return 0, nil, err
			}
			length = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(w.reader, b[:]); err != nil {
				return 0, nil, err
			}
			length = binary.BigEndian.Uint64(b[:])
		}
		if length > 16*1024*1024 {
			return 0, nil, fmt.Errorf("WebSocket frame too large: %d", length)
		}
		var mask []byte
		if masked {
			mask = make([]byte, 4)
			if _, err := io.ReadFull(w.reader, mask); err != nil {
				return 0, nil, err
			}
		}
		data := make([]byte, length)
		if _, err := io.ReadFull(w.reader, data); err != nil {
			return 0, nil, err
		}
		if masked {
			for i := range data {
				data[i] ^= mask[i%4]
			}
		}
		switch opcode {
		case 9: // ping
			if err := w.sendFrame(10, data); err != nil {
				return 0, nil, err
			}
			continue
		case 10: // pong
			continue
		case 8: // close
			code := 0
			if len(data) >= 2 {
				code = int(binary.BigEndian.Uint16(data[:2]))
			}
			reason := ""
			if len(data) > 2 {
				reason = string(data[2:])
			}
			return 0, nil, fmt.Errorf("WebSocket closed (code=%d): %s", code, reason)
		case 0, 1, 2:
			if opcode != 0 {
				w.fragOpcode = int(opcode)
				w.fragments = [][]byte{data}
			} else if w.fragOpcode < 0 {
				return 0, nil, fmt.Errorf("WebSocket continuation frame without start")
			} else {
				w.fragments = append(w.fragments, data)
			}
			if !fin {
				continue
			}
			outOpcode := byte(w.fragOpcode)
			payload := bytes.Join(w.fragments, nil)
			w.fragments = nil
			w.fragOpcode = -1
			return outOpcode, payload, nil
		}
	}
}

func (w *wsConn) recvJSON(deadline time.Time) (map[string]any, error) {
	for {
		remain := time.Until(deadline)
		if remain <= 0 {
			return nil, fmt.Errorf("timeout waiting for a response")
		}
		wait := remain
		if wait > w.timeout {
			wait = w.timeout
		}
		_ = w.conn.SetReadDeadline(time.Now().Add(wait))
		opcode, payload, err := w.recvMessage()
		if err != nil {
			return nil, err
		}
		var text string
		switch opcode {
		case 2:
			if w.channel == nil {
				return nil, fmt.Errorf("binary frame received without caps=1 encryption")
			}
			plaintext, err := w.channel.decryptFrame(payload)
			if err != nil {
				return nil, err
			}
			text = string(plaintext)
		case 1:
			if w.channel != nil {
				return nil, fmt.Errorf("text frame received with caps=1 encryption active")
			}
			text = string(payload)
		default:
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(text), &obj); err != nil {
			preview := text
			if len(preview) > 200 {
				preview = preview[:200]
			}
			return nil, fmt.Errorf("invalid JSON response (%v): %q", err, preview)
		}
		if obj == nil {
			return nil, fmt.Errorf("JSON response is not an object")
		}
		return obj, nil
	}
}

func (w *wsConn) call(seq int, iface, method string, value any) (any, error) {
	if value == nil {
		value = map[string]any{}
	}
	obj := map[string]any{
		"type":   "call",
		"seqId":  seq,
		"iface":  iface,
		"method": method,
		"payload": map[string]any{
			"value": value,
		},
	}
	return w.request(seq, method, obj)
}

func (w *wsConn) getProperty(seq int, iface, prop string) (any, error) {
	obj := map[string]any{
		"type":     "getProperty",
		"seqId":    seq,
		"iface":    iface,
		"property": prop,
	}
	return w.request(seq, prop, obj)
}

func (w *wsConn) request(seq int, label string, obj map[string]any) (any, error) {
	if err := w.sendJSON(obj); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(w.timeout)
	for {
		msg, err := w.recvJSON(deadline)
		if err != nil {
			return nil, err
		}
		if mapStr(msg, "type") != "response" {
			continue
		}
		rawSeq, ok := msg["seqId"]
		if !ok || rawSeq == nil {
			return nil, fmt.Errorf("%s: response without seqId", label)
		}
		rseq, okSeq := intFromAny(rawSeq)
		if !okSeq || rseq != seq {
			continue
		}
		payload := msg["payload"]
		if pm, ok := payload.(map[string]any); ok {
			if errVal, has := pm["error"]; has {
				if em, ok := errVal.(map[string]any); ok {
					prefix := fmt.Sprintf("%s: RPC error", label)
					if code, hasCode := em["code"]; hasCode && code != nil {
						prefix += fmt.Sprintf(" (%v)", code)
					}
					detail := em["msg"]
					if detail == nil {
						detail = em["message"]
					}
					if detail == nil {
						detail = em
					}
					return nil, fmt.Errorf("%s: %v", prefix, detail)
				}
				raw, _ := marshalCompact(errVal)
				return nil, fmt.Errorf("%s: %s", label, string(raw))
			}
			if v, has := pm["value"]; has {
				return v, nil
			}
		}
		return payload, nil
	}
}
