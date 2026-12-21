package main

// SecretStream XChaCha20-Poly1305, compatible with libsodium.
// Ported from alien_installer/vendor/alienroot/srp9016_crypto.py.

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
)

const (
	ssKeyBytes    = 32
	ssHeaderBytes = 24
	ssABytes      = 17
	ssTagMessage  = 0x00
	ssTagRekey    = 0x02
)

func rotl32(v uint32, n int) uint32 {
	return (v << n) | (v >> (32 - n))
}

func chachaQuarter(x *[16]uint32, a, b, c, d int) {
	x[a] += x[b]
	x[d] = rotl32(x[d]^x[a], 16)
	x[c] += x[d]
	x[b] = rotl32(x[b]^x[c], 12)
	x[a] += x[b]
	x[d] = rotl32(x[d]^x[a], 8)
	x[c] += x[d]
	x[b] = rotl32(x[b]^x[c], 7)
}

func chachaRounds(x *[16]uint32) {
	for i := 0; i < 10; i++ {
		chachaQuarter(x, 0, 4, 8, 12)
		chachaQuarter(x, 1, 5, 9, 13)
		chachaQuarter(x, 2, 6, 10, 14)
		chachaQuarter(x, 3, 7, 11, 15)
		chachaQuarter(x, 0, 5, 10, 15)
		chachaQuarter(x, 1, 6, 11, 12)
		chachaQuarter(x, 2, 7, 8, 13)
		chachaQuarter(x, 3, 4, 9, 14)
	}
}

func hchacha20(key, input16 []byte) ([32]byte, error) {
	var out [32]byte
	if len(key) != 32 || len(input16) != 16 {
		return out, errors.New("HChaCha20 requires a 32-byte key and 16-byte input")
	}
	var x [16]uint32
	x[0] = 0x61707865
	x[1] = 0x3320646e
	x[2] = 0x79622d32
	x[3] = 0x6b206574
	for i := 0; i < 8; i++ {
		x[4+i] = binary.LittleEndian.Uint32(key[4*i:])
	}
	for i := 0; i < 4; i++ {
		x[12+i] = binary.LittleEndian.Uint32(input16[4*i:])
	}
	chachaRounds(&x)
	for i := 0; i < 4; i++ {
		binary.LittleEndian.PutUint32(out[4*i:], x[i])
		binary.LittleEndian.PutUint32(out[16+4*i:], x[12+i])
	}
	return out, nil
}

func chacha20Block(key []byte, counter uint32, nonce12 []byte) ([64]byte, error) {
	var out [64]byte
	if len(key) != 32 || len(nonce12) != 12 {
		return out, errors.New("ChaCha20 IETF requires a 32-byte key and a 12-byte nonce")
	}
	var state, x [16]uint32
	state[0] = 0x61707865
	state[1] = 0x3320646e
	state[2] = 0x79622d32
	state[3] = 0x6b206574
	for i := 0; i < 8; i++ {
		state[4+i] = binary.LittleEndian.Uint32(key[4*i:])
	}
	state[12] = counter
	for i := 0; i < 3; i++ {
		state[13+i] = binary.LittleEndian.Uint32(nonce12[4*i:])
	}
	x = state
	chachaRounds(&x)
	for i := 0; i < 16; i++ {
		binary.LittleEndian.PutUint32(out[4*i:], x[i]+state[i])
	}
	return out, nil
}

func chacha20XOR(data, key []byte, counter uint32, nonce12 []byte) []byte {
	out := make([]byte, len(data))
	ctr := counter
	for off := 0; off < len(data); off += 64 {
		block, _ := chacha20Block(key, ctr, nonce12)
		n := len(data) - off
		if n > 64 {
			n = 64
		}
		for i := 0; i < n; i++ {
			out[off+i] = data[off+i] ^ block[i]
		}
		ctr++
	}
	return out
}

func littleEndianBig(b []byte) *big.Int {
	rev := make([]byte, len(b))
	for i := range b {
		rev[len(b)-1-i] = b[i]
	}
	return new(big.Int).SetBytes(rev)
}

func bigToLittleEndian16(n *big.Int) []byte {
	be := n.FillBytes(make([]byte, 16))
	le := make([]byte, 16)
	for i := range be {
		le[15-i] = be[i]
	}
	return le
}

func poly1305Mac(message, key32 []byte) ([]byte, error) {
	if len(key32) != 32 {
		return nil, errors.New("Poly1305 requires a 32-byte key")
	}
	rBytes := make([]byte, 16)
	copy(rBytes, key32[:16])
	rBytes[3] &= 15
	rBytes[7] &= 15
	rBytes[11] &= 15
	rBytes[15] &= 15
	rBytes[4] &= 252
	rBytes[8] &= 252
	rBytes[12] &= 252
	r := littleEndianBig(rBytes)
	s := littleEndianBig(key32[16:32])
	p := new(big.Int).Lsh(big.NewInt(1), 130)
	p.Sub(p, big.NewInt(5))
	acc := new(big.Int)
	for i := 0; i < len(message); i += 16 {
		end := i + 16
		if end > len(message) {
			end = len(message)
		}
		chunk := make([]byte, end-i+1)
		copy(chunk, message[i:end])
		chunk[len(chunk)-1] = 0x01
		n := littleEndianBig(chunk)
		acc.Add(acc, n)
		acc.Mul(acc, r)
		acc.Mod(acc, p)
	}
	acc.Add(acc, s)
	mask := new(big.Int).Lsh(big.NewInt(1), 128)
	mask.Sub(mask, big.NewInt(1))
	acc.And(acc, mask)
	return bigToLittleEndian16(acc), nil
}

type ssState struct {
	key     []byte
	header  []byte
	subkey  []byte
	counter uint32
	inonce  [8]byte
}

func newSSState(key, header []byte) (*ssState, error) {
	if len(key) != ssKeyBytes {
		return nil, fmt.Errorf("SecretStream requires a %d-byte key", ssKeyBytes)
	}
	if len(header) != ssHeaderBytes {
		return nil, fmt.Errorf("SecretStream requires a %d-byte header", ssHeaderBytes)
	}
	sub, err := hchacha20(key, header[:16])
	if err != nil {
		return nil, err
	}
	st := &ssState{
		key:     append([]byte(nil), key...),
		header:  append([]byte(nil), header...),
		subkey:  append([]byte(nil), sub[:]...),
		counter: 1,
	}
	copy(st.inonce[:], header[16:24])
	return st, nil
}

func (s *ssState) nonce() []byte {
	b := make([]byte, 12)
	binary.LittleEndian.PutUint32(b[:4], s.counter)
	copy(b[4:], s.inonce[:])
	return b
}

func (s *ssState) advance(mac []byte, tag byte) {
	for i := 0; i < 8; i++ {
		s.inonce[i] ^= mac[i]
	}
	s.counter++
	if tag&ssTagRekey != 0 || s.counter == 0 {
		s.rekey()
	}
}

func (s *ssState) rekey() {
	material := make([]byte, 0, len(s.subkey)+len(s.inonce))
	material = append(material, s.subkey...)
	material = append(material, s.inonce[:]...)
	stream := chacha20XOR(material, s.subkey, 0, s.nonce())
	s.subkey = append([]byte(nil), stream[:32]...)
	copy(s.inonce[:], stream[32:40])
	s.counter = 1
}

func (s *ssState) polyData(ad, tagBlock, ciphertext []byte, mlen int) []byte {
	data := make([]byte, 0, len(ad)+16+64+len(ciphertext)+16+16)
	data = append(data, ad...)
	pad1 := (16 - len(ad)) & 0x0F
	data = append(data, make([]byte, pad1)...)
	data = append(data, tagBlock...)
	data = append(data, ciphertext...)
	pad2 := (16 - 64 + mlen) & 0x0F
	data = append(data, make([]byte, pad2)...)
	var lenb [8]byte
	binary.LittleEndian.PutUint64(lenb[:], uint64(len(ad)))
	data = append(data, lenb[:]...)
	binary.LittleEndian.PutUint64(lenb[:], uint64(64+mlen))
	data = append(data, lenb[:]...)
	return data
}

type ssPush struct {
	*ssState
	header []byte
}

func newSSPush(key, header []byte) (*ssPush, error) {
	if header == nil {
		header = make([]byte, ssHeaderBytes)
		if _, err := rand.Read(header); err != nil {
			return nil, err
		}
	}
	base, err := newSSState(key, header)
	if err != nil {
		return nil, err
	}
	return &ssPush{ssState: base, header: append([]byte(nil), header...)}, nil
}

func (p *ssPush) encrypt(message, ad []byte, tag byte) ([]byte, error) {
	nonce := p.nonce()
	ks0, err := chacha20Block(p.subkey, 0, nonce)
	if err != nil {
		return nil, err
	}
	polyKey := ks0[:32]
	ks1, err := chacha20Block(p.subkey, 1, nonce)
	if err != nil {
		return nil, err
	}
	tagBlock := ks1
	tagBlock[0] ^= tag & 0xFF
	ciphertext := chacha20XOR(message, p.subkey, 2, nonce)
	mac, err := poly1305Mac(p.polyData(ad, tagBlock[:], ciphertext, len(message)), polyKey)
	if err != nil {
		return nil, err
	}
	p.advance(mac, tag)
	out := make([]byte, 0, 1+len(ciphertext)+len(mac))
	out = append(out, tagBlock[0])
	out = append(out, ciphertext...)
	out = append(out, mac...)
	return out, nil
}

type ssPull struct {
	*ssState
}

func newSSPull(key, header []byte) (*ssPull, error) {
	base, err := newSSState(key, header)
	if err != nil {
		return nil, err
	}
	return &ssPull{ssState: base}, nil
}

func (p *ssPull) decrypt(payload, ad []byte) ([]byte, byte, error) {
	if len(payload) < ssABytes {
		return nil, 0, errors.New("SecretStream frame too short")
	}
	mlen := len(payload) - ssABytes
	encTag := payload[0]
	ciphertext := payload[1 : 1+mlen]
	storedMac := payload[1+mlen : 1+mlen+16]
	nonce := p.nonce()
	ks0, err := chacha20Block(p.subkey, 0, nonce)
	if err != nil {
		return nil, 0, err
	}
	polyKey := ks0[:32]
	ks1, err := chacha20Block(p.subkey, 1, nonce)
	if err != nil {
		return nil, 0, err
	}
	tag := encTag ^ ks1[0]
	tagBlock := ks1
	tagBlock[0] = encTag
	mac, err := poly1305Mac(p.polyData(ad, tagBlock[:], ciphertext, mlen), polyKey)
	if err != nil {
		return nil, 0, err
	}
	if subtle.ConstantTimeCompare(mac, storedMac) != 1 {
		return nil, 0, errors.New("invalid SecretStream MAC")
	}
	plaintext := chacha20XOR(ciphertext, p.subkey, 2, nonce)
	p.advance(mac, tag)
	return plaintext, tag, nil
}

type ssChannel struct {
	key             []byte
	push            *ssPush
	sendHeader      []byte
	pull            *ssPull
	pullHeader      []byte
	fixedPullHeader []byte
}

func newSSChannel(key []byte) (*ssChannel, error) {
	push, err := newSSPush(key, nil)
	if err != nil {
		return nil, err
	}
	return &ssChannel{key: append([]byte(nil), key...), push: push}, nil
}

func (c *ssChannel) encryptFrame(plaintext []byte) ([]byte, error) {
	first := c.sendHeader == nil
	body, err := c.push.encrypt(plaintext, []byte{0x01}, ssTagMessage)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 1+ssHeaderBytes+len(body))
	out = append(out, 0x01)
	if first {
		c.sendHeader = append([]byte(nil), c.push.header...)
		out = append(out, c.sendHeader...)
	}
	out = append(out, body...)
	return out, nil
}

func (c *ssChannel) decryptFrame(frame []byte) ([]byte, error) {
	if len(frame) == 0 {
		return nil, errors.New("empty binary frame")
	}
	if frame[0] != 0x01 {
		return nil, fmt.Errorf("unsupported binary frame version: 0x%02x", frame[0])
	}
	rest := frame[1:]
	if c.pull == nil {
		var header []byte
		if c.fixedPullHeader != nil {
			header = c.fixedPullHeader
		} else {
			if len(rest) < ssHeaderBytes+ssABytes {
				return nil, errors.New("first binary frame too short for header and ciphertext")
			}
			header = append([]byte(nil), rest[:ssHeaderBytes]...)
			rest = rest[ssHeaderBytes:]
			c.pullHeader = header
		}
		pull, err := newSSPull(c.key, header)
		if err != nil {
			return nil, err
		}
		c.pull = pull
	}
	plaintext, tag, err := c.pull.decrypt(rest, []byte{0x01})
	if err != nil {
		return nil, fmt.Errorf("cannot decrypt caps=1 frame: %v", err)
	}
	if tag != ssTagMessage {
		return nil, fmt.Errorf("unexpected SecretStream tag: %d", tag)
	}
	return plaintext, nil
}
