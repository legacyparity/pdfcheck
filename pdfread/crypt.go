package pdfread

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rc4"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"hash"
)

// The standard security handler (PDF 32000-1 7.6.3, ISO 32000-2 7.6.4) with
// an empty user password: the usual case for statements and forms that
// restrict printing or copying but open without asking. RC4 40 to 128 bit,
// AES-128 and AES-256 are read. A file that needs a password is refused.

var padding = []byte{
	0x28, 0xBF, 0x4E, 0x5E, 0x4E, 0x75, 0x8A, 0x41, 0x64, 0x00, 0x4E, 0x56, 0xFF, 0xFA, 0x01, 0x08,
	0x2E, 0x2E, 0x00, 0xB6, 0xD0, 0x68, 0x3E, 0x80, 0x2F, 0x0C, 0xA9, 0xFE, 0x64, 0x53, 0x69, 0x7A,
}

type crypter struct {
	key     []byte
	strAES  bool // strings
	stmAES  bool // streams
	strNone bool
	stmNone bool
	v       int
	encMeta bool
	encObj  int // the Encrypt dictionary's own object number
}

// ErrPassword is returned for encrypted files that need a password to open.
var ErrPassword = errors.New("encrypted PDF file needs a password to open")

func (f *File) setupCrypt() error {
	encRef, _ := f.Trailer["Encrypt"].(Ref)
	ed := f.Dict(f.Trailer["Encrypt"])
	if ed == nil {
		return errors.New("encrypted PDF file with an unreadable Encrypt dictionary")
	}
	if n, _ := ed["Filter"].(Name); n != "Standard" {
		return errors.New("encrypted PDF files with the " + string(n) + " security handler are not supported")
	}
	num := func(k Name) int { v, _ := f.Num(ed[k]); return int(v) }
	str := func(k Name) []byte { s, _ := f.Resolve(ed[k]).(String); return []byte(s) }
	c := &crypter{v: num("V"), encMeta: true, encObj: encRef.Num}
	if b, ok := ed["EncryptMetadata"].(bool); ok {
		c.encMeta = b
	}
	r := num("R")
	o, u, p := str("O"), str("U"), uint32(int32(num("P")))
	var id0 []byte
	if ids := f.Array(f.Trailer["ID"]); len(ids) > 0 {
		s, _ := f.Resolve(ids[0]).(String)
		id0 = []byte(s)
	}
	switch c.v {
	case 1, 2, 4, 5:
	default:
		return errors.New("encrypted PDF files of this kind are not supported")
	}
	if c.v >= 4 {
		cf := f.Dict(ed["CF"])
		method := func(k Name) (aes, none bool) {
			name, _ := ed[k].(Name)
			if name == "" || name == "Identity" {
				return false, true
			}
			d := f.Dict(cf[name])
			m, _ := d["CFM"].(Name)
			switch m {
			case "AESV2", "AESV3":
				return true, false
			case "None":
				return false, true
			}
			return false, false
		}
		c.strAES, c.strNone = method("StrF")
		c.stmAES, c.stmNone = method("StmF")
	}
	if r >= 5 {
		if len(u) < 48 {
			return errors.New("encrypted PDF file with a damaged password entry")
		}
		h := hash6(nil, u[32:40], nil, r)
		if !bytes.Equal(h, u[:32]) {
			return ErrPassword
		}
		ik := hash6(nil, u[40:48], nil, r)
		ue := str("UE")
		if len(ue) < 32 {
			return errors.New("encrypted PDF file with a damaged password entry")
		}
		blk, _ := aes.NewCipher(ik)
		key := make([]byte, 32)
		cipher.NewCBCDecrypter(blk, make([]byte, 16)).CryptBlocks(key, ue[:32])
		c.key = key
		f.crypt = c
		return nil
	}
	n := 5
	if r >= 3 {
		n = num("Length") / 8
		if n < 5 || n > 16 {
			n = 16
		}
	}
	m := md5.New()
	m.Write(padding)
	m.Write(o)
	var pb [4]byte
	binary.LittleEndian.PutUint32(pb[:], p)
	m.Write(pb[:])
	m.Write(id0)
	if r >= 4 && !c.encMeta {
		m.Write([]byte{0xff, 0xff, 0xff, 0xff})
	}
	key := m.Sum(nil)
	if r >= 3 {
		for i := 0; i < 50; i++ {
			s := md5.Sum(key[:n])
			key = s[:]
		}
	}
	key = key[:n]
	// Check the empty user password.
	if r == 2 {
		out := make([]byte, 32)
		rc, _ := rc4.NewCipher(key)
		rc.XORKeyStream(out, padding)
		if len(u) < 32 || !bytes.Equal(out, u[:32]) {
			return ErrPassword
		}
	} else {
		s := md5.Sum(append(append([]byte{}, padding...), id0...))
		out := s[:]
		k2 := make([]byte, len(key))
		for i := 0; i < 20; i++ {
			for j := range key {
				k2[j] = key[j] ^ byte(i)
			}
			rc, _ := rc4.NewCipher(k2)
			rc.XORKeyStream(out, out)
		}
		if len(u) < 16 || !bytes.Equal(out, u[:16]) {
			return ErrPassword
		}
	}
	c.key = key
	f.crypt = c
	return nil
}

// hash6 is algorithm 2.A (R5: one SHA-256) and 2.B (R6) for the user
// password, here always empty.
func hash6(pw, salt, udata []byte, r int) []byte {
	h := sha256.New()
	h.Write(pw)
	h.Write(salt)
	h.Write(udata)
	k := h.Sum(nil)
	if r == 5 {
		return k
	}
	for i := 0; ; i++ {
		k1 := bytes.Repeat(append(append(append([]byte{}, pw...), k...), udata...), 64)
		blk, _ := aes.NewCipher(k[:16])
		e := make([]byte, len(k1))
		cipher.NewCBCEncrypter(blk, k[16:32]).CryptBlocks(e, k1)
		sum := 0
		for _, b := range e[:16] {
			sum += int(b)
		}
		var hh hash.Hash
		switch sum % 3 {
		case 0:
			hh = sha256.New()
		case 1:
			hh = sha512.New384()
		default:
			hh = sha512.New()
		}
		hh.Write(e)
		k = hh.Sum(nil)
		if i >= 63 && int(e[len(e)-1]) <= i-32 {
			break
		}
	}
	return k[:32]
}

func (c *crypter) objKey(num, gen int, useAES bool) []byte {
	if c.v == 5 {
		return c.key
	}
	b := append([]byte{}, c.key...)
	b = append(b, byte(num), byte(num>>8), byte(num>>16), byte(gen), byte(gen>>8))
	if useAES {
		b = append(b, "sAlT"...)
	}
	s := md5.Sum(b)
	return s[:min(len(c.key)+5, 16)]
}

func (c *crypter) decrypt(data []byte, num, gen int, useAES bool) []byte {
	key := c.objKey(num, gen, useAES)
	if !useAES {
		out := make([]byte, len(data))
		rc, _ := rc4.NewCipher(key)
		rc.XORKeyStream(out, data)
		return out
	}
	if len(data) < 32 || len(data)%16 != 0 {
		if len(data) == 16 { // an empty string: the IV alone
			return nil
		}
		return nil
	}
	blk, err := aes.NewCipher(key)
	if err != nil {
		return nil
	}
	out := make([]byte, len(data)-16)
	cipher.NewCBCDecrypter(blk, data[:16]).CryptBlocks(out, data[16:])
	if p := int(out[len(out)-1]); p >= 1 && p <= 16 && p <= len(out) {
		out = out[:len(out)-p]
	}
	return out
}

// decryptObject decrypts the strings and stream data of a top-level object.
func (f *File) decryptObject(v any, num, gen int) any {
	c := f.crypt
	if c == nil || num == c.encObj {
		return v
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch t := v.(type) {
		case String:
			if c.strNone {
				return t
			}
			return String(c.decrypt(t, num, gen, c.strAES))
		case Array:
			for i := range t {
				t[i] = walk(t[i])
			}
			return t
		case Dict:
			for k, x := range t {
				t[k] = walk(x)
			}
			return t
		case Stream:
			t.Dict = walk(t.Dict).(Dict)
			typ, _ := t.Dict["Type"].(Name)
			if typ == "XRef" || c.stmNone || (typ == "Metadata" && !c.encMeta) {
				return t
			}
			if fl, _ := t.Dict["Filter"].(Name); fl == "Crypt" {
				return t
			}
			t.Raw = c.decrypt(t.Raw, num, gen, c.stmAES)
			return t
		}
		return v
	}
	return walk(v)
}
