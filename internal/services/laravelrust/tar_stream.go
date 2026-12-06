package laravelrust

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"strconv"
)

// physicalTarStream validates framing hidden by tar.Reader, including GNU
// long-name headers, per-member padding and both physical terminator blocks.
// The caller owns the overall decompression limit and trailing gzip reads.
type physicalTarStream struct {
	source    io.Reader
	block     [512]byte
	buffer    []byte
	remaining int64
	padding   int64
	headers   int
	longName  bool
	firstZero bool
	complete  bool
}

func (r *physicalTarStream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(r.buffer) != 0 {
		n := copy(p, r.buffer)
		r.buffer = r.buffer[n:]
		return n, nil
	}
	if r.remaining > 0 {
		if r.longName {
			name := make([]byte, r.remaining)
			if _, err := io.ReadFull(r.source, name); err != nil {
				return 0, err
			}
			if len(name) < 2 || bytes.IndexByte(name, 0) != len(name)-1 {
				return 0, errors.New("Rust archive GNU name is not exactly NUL terminated")
			}
			r.buffer, r.remaining = name, 0
			return r.Read(p)
		}
		n, err := io.ReadFull(r.source, p[:min(int64(len(p)), r.remaining)])
		r.remaining -= int64(n)
		return n, err
	}
	if r.padding > 0 {
		padding := r.block[:r.padding]
		if _, err := io.ReadFull(r.source, padding); err != nil {
			return 0, err
		}
		if !allZero(padding) {
			return 0, errors.New("Rust archive member has nonzero tar padding")
		}
		r.buffer, r.padding = padding, 0
		return r.Read(p)
	}
	if r.complete {
		return 0, io.EOF
	}
	if _, err := io.ReadFull(r.source, r.block[:]); err != nil {
		return 0, err
	}
	if allZero(r.block[:]) {
		if r.longName {
			return 0, errors.New("Rust archive GNU name has no following member")
		}
		r.complete, r.firstZero = r.firstZero, true
	} else {
		if r.firstZero {
			return 0, errors.New("Rust archive has an invalid second tar terminator block")
		}
		r.headers++
		if r.headers > 40000 {
			return 0, errors.New("Rust archive physical member count exceeds its limit")
		}
		size, err := strconv.ParseInt(string(bytes.Trim(r.block[124:136], " \x00")), 8, 64)
		if err != nil || size < 0 || size > 512<<20 {
			return 0, errors.New("invalid Rust archive physical member size")
		}
		switch r.block[156] {
		case tar.TypeReg, tar.TypeRegA:
			r.longName = false
		case tar.TypeDir:
			if size != 0 {
				return 0, errors.New("nonempty physical Rust archive directory")
			}
			r.longName = false
		case tar.TypeGNULongName:
			if r.longName || size == 0 || size > 4096 {
				return 0, errors.New("invalid Rust archive GNU long-name member")
			}
			r.longName = true
		default:
			return 0, errors.New("unsupported physical Rust archive member")
		}
		r.remaining, r.padding = size, (512-size%512)%512
	}
	r.buffer = r.block[:]
	return r.Read(p)
}

func allZero(block []byte) bool {
	for _, octet := range block {
		if octet != 0 {
			return false
		}
	}
	return true
}
