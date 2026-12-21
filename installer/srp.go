package main

// SRP-6a client and WebSocket TLS :9016 session for the AmpliFi Alien
// ajconfd service. Ported from alien_installer/vendor/alienroot/srp9016.py
// and alien_rpc.py (DSGM-GMSD/amplifi-alien-root, MIT).

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	srpNHex = "AC6BDB41324A9A9BF166DE5E1389582FAF72B6651987EE07FC3192943DB56050" +
		"A37329CBB4A099ED8193E0757767A13DD52312AB4B03310DCD7F48A9DA04FD50" +
		"E8083969EDB767B0CF6095179A163AB3661A05FBD5FAAAE82918A9962F0B93B8" +
		"55F97993EC975EEAA80D740ADBF4FF747359D041D5C33EA71D281E446B14773B" +
		"CA97B43A23FB801676BD207A436C6481F1D2B9078717461A5B9D32E688F87748" +
		"544523B524B0D57D5EA77A2775D2ECFA032CFBDBF52FB3786160279004E57AE6" +
		"AF874E7303CE53299CCC041C7BC308D82A5698F3A8D0C38271AE35F8E9DBFBB6" +
		"94B5C803D89F7AE435DE236D525F54759B65E372FCD68EF20FA7111F9E4AFF73"

	authIface        = "com.ubnt.UnifiHome.Auth"
	unsecureIface    = "com.ubnt.UnifiHome.Unsecure"
	clusterNodeIface = "com.ubnt.UnifiHome.ClusterNode"
	alienIfacePrefix = "com.ubnt.UnifiHome."
	srpPBKDF2Iters   = 42000
)

var (
	srpN, _ = new(big.Int).SetString(srpNHex, 16)
	srpG    = big.NewInt(2)
)

type srpResult struct {
	A, B, M1, ExpectedHAMK, Salt *big.Int
	K                            []byte
}

func b64decodeAny(s string) ([]byte, error) {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
	if rem := len(clean) % 4; rem != 0 {
		clean += strings.Repeat("=", 4-rem)
	}
	data, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func b64Int(n *big.Int) string {
	return base64.StdEncoding.EncodeToString(n.Bytes())
}

func sha256Sum(data []byte) []byte {
	sum := sha256.Sum256(data)
	return sum[:]
}

func pad256(n *big.Int) []byte {
	buf := make([]byte, 256)
	n.FillBytes(buf)
	return buf
}

func hNum(n *big.Int) *big.Int {
	return new(big.Int).SetBytes(sha256Sum(n.Bytes()))
}

func hPadded(a, b *big.Int) *big.Int {
	data := append(pad256(a), pad256(b)...)
	return new(big.Int).SetBytes(sha256Sum(data))
}

func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	numBlocks := (keyLen + hashLen - 1) / hashLen
	var dk []byte
	buf := make([]byte, 4)
	for block := 1; block <= numBlocks; block++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(buf, uint32(block))
		prf.Write(buf)
		u := prf.Sum(nil)
		t := make([]byte, len(u))
		copy(t, u)
		for i := 1; i < iter; i++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		dk = append(dk, t...)
	}
	return dk[:keyLen]
}

func computeSRP(password, user, saltB64, bB64 string) (*srpResult, error) {
	saltBytes, err := b64decodeAny(saltB64)
	if err != nil {
		return nil, fmt.Errorf("invalid salt: %v", err)
	}
	salt := new(big.Int).SetBytes(saltBytes)
	saltMin := salt.Bytes()
	bBytes, err := b64decodeAny(bB64)
	if err != nil {
		return nil, fmt.Errorf("invalid B: %v", err)
	}
	B := new(big.Int).SetBytes(bBytes)
	if new(big.Int).Mod(B, srpN).Sign() == 0 {
		return nil, errors.New("Bad B: B mod N == 0")
	}
	dk := pbkdf2SHA256([]byte(password), saltMin, srpPBKDF2Iters, 32)
	innerInput := append([]byte(user+":"), dk...)
	inner := sha256Sum(innerInput)
	x := new(big.Int).SetBytes(sha256Sum(append(append([]byte(nil), saltMin...), inner...)))

	limit := new(big.Int).Lsh(big.NewInt(1), 256)
	a, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, err
	}
	if a.Sign() == 0 {
		a = big.NewInt(1)
	}
	A := new(big.Int).Exp(srpG, a, srpN)
	if new(big.Int).Mod(A, srpN).Sign() == 0 {
		return nil, errors.New("Bad A: A mod N == 0")
	}
	k := hPadded(srpN, srpG)
	u := hPadded(A, B)
	gx := new(big.Int).Exp(srpG, x, srpN)
	base := new(big.Int).Sub(B, new(big.Int).Mul(k, gx))
	base.Mod(base, srpN)
	if base.Sign() == 0 {
		return nil, errors.New("S == 0: B - k*g^x mod N is zero")
	}
	exp := new(big.Int).Add(a, new(big.Int).Mul(u, x))
	S := new(big.Int).Exp(base, exp, srpN)
	K := sha256Sum(S.Bytes())

	hN := sha256Sum(srpN.Bytes())
	hG := sha256Sum(srpG.Bytes())
	xorNG := make([]byte, len(hN))
	for i := range hN {
		xorNG[i] = hN[i] ^ hG[i]
	}
	hUser := sha256Sum([]byte(user))
	m1Input := make([]byte, 0, len(xorNG)+len(hUser)+len(salt.Bytes())+len(A.Bytes())+len(B.Bytes())+len(K))
	m1Input = append(m1Input, xorNG...)
	m1Input = append(m1Input, hUser...)
	m1Input = append(m1Input, salt.Bytes()...)
	m1Input = append(m1Input, A.Bytes()...)
	m1Input = append(m1Input, B.Bytes()...)
	m1Input = append(m1Input, K...)
	M1 := new(big.Int).SetBytes(sha256Sum(m1Input))
	hamkInput := make([]byte, 0, len(A.Bytes())+len(M1.Bytes())+len(K))
	hamkInput = append(hamkInput, A.Bytes()...)
	hamkInput = append(hamkInput, M1.Bytes()...)
	hamkInput = append(hamkInput, K...)
	expectedHAMK := new(big.Int).SetBytes(sha256Sum(hamkInput))
	return &srpResult{A: A, B: B, Salt: salt, K: K, M1: M1, ExpectedHAMK: expectedHAMK}, nil
}

func ifaceFull(name string) string {
	if strings.HasPrefix(name, "com.") {
		return name
	}
	return alienIfacePrefix + name
}

type alienSession struct {
	host    string
	port    int
	timeout time.Duration
	user    string
	caps    int
	seq     int
	ws      *wsConn
	conn    net.Conn
}

func newAlienSession(host string, port int, timeout time.Duration, user string, caps int) *alienSession {
	if user == "" {
		user = "admin"
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &alienSession{host: host, port: port, timeout: timeout, user: user, caps: caps}
}

func (s *alienSession) connect(password string) error {
	dialer := &net.Dialer{Timeout: s.timeout}
	raw, err := tls.DialWithDialer(dialer, "tcp", net.JoinHostPort(s.host, strconv.Itoa(s.port)), &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // local router uses a self-signed certificate
		ServerName:         s.host,
	})
	if err != nil {
		return err
	}
	s.conn = raw
	ws, _, err := wsHandshake(raw, s.host, s.port, "/", s.timeout)
	if err != nil {
		raw.Close()
		s.conn = nil
		return err
	}
	s.ws = ws

	s.seq = 1
	s.seq++
	if _, err := s.ws.getProperty(s.seq-1, unsecureIface, "InitialSetupDone"); err != nil {
		return err
	}
	s.seq++
	v1Raw, err := s.ws.call(s.seq-1, authIface, "SrpServerAuth", map[string]any{"user": s.user, "caps": s.caps})
	if err != nil {
		return err
	}
	v1 := mapFromAny(v1Raw)
	if v1 == nil {
		return fmt.Errorf("unexpected SrpServerAuth/1: %v", v1Raw)
	}
	bStr := mapStr(v1, "B")
	sStr := mapStr(v1, "s")
	if bStr == "" || sStr == "" {
		return fmt.Errorf("unexpected SrpServerAuth/1: %v", v1)
	}
	serverCaps := 0
	if c, ok := intFromAny(v1["caps"]); ok {
		serverCaps = c
	}
	srp, err := computeSRP(password, s.user, sStr, bStr)
	if err != nil {
		return err
	}
	s.seq++
	v2Raw, err := s.ws.call(s.seq-1, authIface, "SrpServerAuth", map[string]any{
		"A": b64Int(srp.A),
		"M": b64Int(srp.M1),
	})
	if err != nil {
		return err
	}
	v2 := mapFromAny(v2Raw)
	if v2 == nil || mapStr(v2, "HAMK") == "" {
		return fmt.Errorf("SrpServerAuth/2 without HAMK: %v", v2Raw)
	}
	hamkBytes, err := b64decodeAny(mapStr(v2, "HAMK"))
	if err != nil {
		return fmt.Errorf("invalid HAMK: %v", err)
	}
	got := new(big.Int).SetBytes(hamkBytes)
	if got.Cmp(srp.ExpectedHAMK) != 0 {
		return errors.New("invalid HAMK")
	}
	switch serverCaps {
	case 1:
		if err := s.ws.enableEncryption(srp.K); err != nil {
			return err
		}
	case 0:
	default:
		return fmt.Errorf("unsupported server_caps: %d", serverCaps)
	}
	s.seq++
	if _, err := s.ws.call(s.seq-1, clusterNodeIface, "SetPeerCaps", map[string]any{
		"platform":          "android",
		"device_model_hint": "CLI",
		"friendly_name":     "srp9016",
		"protocol_version":  1,
	}); err != nil {
		return err
	}
	return nil
}

func (s *alienSession) call(iface, method string, value any) (any, error) {
	s.seq++
	return s.ws.call(s.seq-1, ifaceFull(iface), method, value)
}

func (s *alienSession) close() {
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
}
