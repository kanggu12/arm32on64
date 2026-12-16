package backup

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"
)

// Password is what a person types on the phone where Android wants a password for the backup: an old phone whose whole
// storage is encrypted gives none without. It seals the backup on its way over the cable, and nothing that is kept.
const Password = "1234"

// sealedHead is how many lines follow the fourth one in a backup with a password: the salt of the password, the salt of
// a checksum that this does not need, the rounds, the first block of the key's envelope, and the envelope.
const sealedHead = 5

// unseal opens a backup with a password, from the lines that follow its fourth one. Android makes a key from the password
// (PBKDF2, 256 bits), which opens an envelope with the key of the data (AES, CBC).
func unseal(r io.Reader, head [sealedHead]string, password string) (io.Reader, error) {
	salt, err := hex.DecodeString(head[0])
	if err != nil {
		return nil, errCut
	}
	rounds, err := strconv.Atoi(head[2])
	if err != nil || rounds < 1 || rounds > 10_000_000 {
		return nil, errCut
	}
	iv, err := hex.DecodeString(head[3])
	if err != nil || len(iv) != aes.BlockSize {
		return nil, errCut
	}
	envelope, err := hex.DecodeString(head[4])
	if err != nil || len(envelope) == 0 || len(envelope)%aes.BlockSize != 0 {
		return nil, errCut
	}
	key, err := pbkdf2.Key(sha1.New, password, salt, rounds, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(envelope, envelope)
	// In it, each after its length: the data's first block, its key, and a checksum.
	in := bytes.NewReader(envelope)
	next := func(want int) ([]byte, error) {
		if n, err := in.ReadByte(); err != nil || int(n) != want {
			return nil, ErrSealed
		}
		b := make([]byte, want)
		_, err := io.ReadFull(in, b)
		return b, err
	}
	// Another password gives another key, and with it an envelope full of noise.
	if iv, err = next(aes.BlockSize); err != nil {
		return nil, ErrSealed
	}
	if key, err = next(32); err != nil {
		return nil, ErrSealed
	}
	if block, err = aes.NewCipher(key); err != nil {
		return nil, err
	}
	return &unsealer{r: r, mode: cipher.NewCBCDecrypter(block, iv)}, nil
}

// unsealer reads what AES with CBC sealed, and takes the padding off its end.
type unsealer struct {
	r    io.Reader
	mode cipher.BlockMode
	buf  [1 << 15]byte // what was read, its whole blocks opened
	out  []byte        // the part of buf that is ready
	last [aes.BlockSize]byte
	held bool // last has an opened block, which may be the one with the padding
	err  error
}

func (u *unsealer) Read(p []byte) (int, error) {
	for len(u.out) == 0 {
		if u.err != nil {
			return 0, u.err
		}
		// Room for the block held back before the new ones.
		n, err := io.ReadFull(u.r, u.buf[aes.BlockSize:])
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			u.err = err
			return 0, err
		}
		if n%aes.BlockSize != 0 {
			u.err = errCut
			return 0, u.err
		}
		start, end := aes.BlockSize, aes.BlockSize+n
		u.mode.CryptBlocks(u.buf[start:end], u.buf[start:end])
		if u.held {
			copy(u.buf[:], u.last[:])
			start = 0
		}
		u.held = false
		if err == nil {
			// More may follow: the last block waits for it.
			end -= aes.BlockSize
			copy(u.last[:], u.buf[end:])
			u.held = true
		} else {
			u.err = io.EOF
			if end == start {
				u.err = errCut
				return 0, u.err
			}
			pad := int(u.buf[end-1])
			if pad < 1 || pad > aes.BlockSize {
				u.err = fmt.Errorf("%w: its end is missing", errCut)
				return 0, u.err
			}
			end -= pad
		}
		u.out = u.buf[start:end]
	}
	n := copy(p, u.out)
	u.out = u.out[n:]
	return n, nil
}
