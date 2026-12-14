package main

import (
	"archive/zip"
	"compress/flate"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"github.com/saranrapjs/deflate64"
	"hash"
	"hash/crc32"
	"io"

	"github.com/bodgit/sevenzip"
	"github.com/nwaples/rardecode/v2"
	securezip "github.com/yeka/zip"
)

var errPassword = errors.New("需要压缩包密码")

func needsPassword(err error) bool {
	var z *sevenzip.ReadError
	return errors.Is(err, errPassword) || errors.Is(err, securezip.ErrPassword) ||
		errors.Is(err, rardecode.ErrArchiveEncrypted) || errors.Is(err, rardecode.ErrArchivedFileEncrypted) ||
		errors.Is(err, rardecode.ErrBadPassword) || errors.As(err, &z) && z.Encrypted
}

// Older RAR archives have no separate password verifier. Only retry a
// header error when the reader already asked for a password on this input.
func encryptedHeaderError(err error) bool {
	return errors.Is(err, rardecode.ErrBadHeaderCRC)
}

// The bundled ZIP reader buffers an entire traditional encrypted member.
// Use its ZipCrypto implementation in blocks instead, including the 12-byte
// verification header and the final CRC of the uncompressed content.
type legacyCipher struct {
	src io.Reader
	key *securezip.ZipCrypto
}

func (c legacyCipher) Read(p []byte) (int, error) {
	n, err := c.src.Read(p)
	if n > 0 {
		copy(p, c.key.Decrypt(p[:n]))
	}
	return n, err
}

type legacyReader struct {
	io.ReadCloser
	sum  hash.Hash32
	want uint32
}

func (r *legacyReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.sum.Write(p[:n])
	if err == io.EOF && r.sum.Sum32() != r.want {
		err = zip.ErrChecksum
	}
	return n, err
}
func checkedMethod(f *zip.File, src io.Reader) (io.ReadCloser, error) {
	var r io.ReadCloser
	switch f.Method {
	case 14:
		n := f.UncompressedSize64
		if f.Flags&2 != 0 {
			n = ^uint64(0)
		}
		r = readZipLZMA(src, n)
	case 98:
		r = readPPMd(src, f.UncompressedSize64)
	case 9:
		r = deflate64.NewReader(src)
	default:
		return nil, zip.ErrAlgorithm
	}
	return &legacyReader{r, crc32.NewIEEE(), f.CRC32}, nil
}
func openLegacy(f *zip.File, pw string) (io.ReadCloser, error) {
	src, err := f.OpenRaw()
	if err != nil {
		return nil, err
	}
	stream := legacyCipher{src, securezip.NewZipCrypto([]byte(pw))}
	var header [12]byte
	if _, err = io.ReadFull(stream, header[:]); err != nil {
		return nil, err
	}
	check := byte(f.CRC32 >> 24)
	if f.Flags&8 != 0 {
		check = byte(f.ModifiedTime >> 8)
	}
	if header[11] != check {
		return nil, errPassword
	}
	var r io.ReadCloser
	switch f.Method {
	case 9, 14, 98:
		return checkedMethod(f, stream)
	case zip.Store:
		r = io.NopCloser(stream)
	case zip.Deflate:
		r = flate.NewReader(stream)
	default:
		return nil, zip.ErrAlgorithm
	}
	return &legacyReader{r, crc32.NewIEEE(), f.CRC32}, nil
}

const bufferedAES = 8 << 20

func aesKeyBytes(f *zip.File) int {
	for extra := f.Extra; len(extra) >= 4; {
		tag, n := binary.LittleEndian.Uint16(extra), int(binary.LittleEndian.Uint16(extra[2:]))
		extra = extra[4:]
		if n > len(extra) {
			break
		}
		if tag == 0x9901 && n == 7 && (extra[0] == 1 || extra[0] == 2) && extra[1] == 0 && extra[4] >= 1 && extra[4] <= 3 {
			return 8 * (int(extra[4]) + 1)
		}
		extra = extra[n:]
	}
	return 0
}

// Authenticate large WinZip AES members before streaming from the same
// archive. A DEFLATE reader can stop at its end marker before it sees EOF
// from the underlying stream, so deferred authentication alone is insufficient.
func authenticateAES(ctx context.Context, f *zip.File, pw string) error {
	n := aesKeyBytes(f)
	if n == 0 || f.CompressedSize64 < uint64(n/2+12) || f.CompressedSize64 > maxExpand {
		return zip.ErrFormat
	}
	raw, err := f.OpenRaw()
	if err != nil {
		return err
	}
	salt := make([]byte, n/2+2)
	if _, err = io.ReadFull(raw, salt); err != nil {
		return err
	}
	key, err := pbkdf2.Key(sha1.New, pw, salt[:n/2], 1000, 2*n+2)
	if err != nil {
		return err
	}
	defer clear(key)
	if !hmac.Equal(salt[n/2:], key[2*n:]) {
		return errPassword
	}
	mac := hmac.New(sha1.New, key[n:2*n])
	if _, err = io.CopyN(mac, cancelReader{ctx, raw}, int64(f.CompressedSize64)-int64(len(salt))-10); err != nil {
		return err
	}
	var tag [10]byte
	if _, err = io.ReadFull(raw, tag[:]); err != nil {
		return err
	}
	if !hmac.Equal(tag[:], mac.Sum(nil)[:10]) {
		return securezip.ErrAuthentication
	}
	return nil
}

// 7z may encrypt just the file streams, leaving a readable directory.
// Probe one stream before presenting it. CRC covers stored, small members too.
func probe7z(ctx context.Context, files []*sevenzip.File) error {
	for _, f := range files {
		if f.UncompressedSize == 0 || f.FileInfo().IsDir() {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		defer r.Close()
		h := crc32.NewIEEE()
		n, err := io.Copy(h, io.LimitReader(cancelReader{ctx, r}, 64<<10))
		if err != nil {
			return err
		}
		if uint64(n) == f.UncompressedSize && f.CRC32 != 0 && h.Sum32() != f.CRC32 {
			return errPassword
		}
		break
	}
	return nil
}
