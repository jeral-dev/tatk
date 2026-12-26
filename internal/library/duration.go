package library

import (
	"bytes"
	"encoding/binary"
	"os"
	"time"
)

// flacDuration obtiene la duración desde el bloque STREAMINFO de un FLAC:
// sample rate (20 bits) y total de samples (36 bits).
func flacDuration(f *os.File, size int64) time.Duration {
	if size < 42 {
		return 0
	}
	magic := make([]byte, 4)
	if n, err := f.ReadAt(magic, 0); err != nil || n != 4 || string(magic) != "fLaC" {
		return 0
	}
	// STREAMINFO es el primer bloque de metadatos: cabecera de 4 bytes y 34 de payload.
	header := make([]byte, 4)
	if n, err := f.ReadAt(header, 4); err != nil || n != 4 {
		return 0
	}
	if header[0]&0x7f != 0 {
		return 0
	}
	length := int64(header[1])<<16 | int64(header[2])<<8 | int64(header[3])
	if length < 34 {
		return 0
	}
	info := make([]byte, 34)
	if n, err := f.ReadAt(info, 8); err != nil || n != 34 {
		return 0
	}
	sampleRate := uint32(info[10])<<12 | uint32(info[11])<<4 | uint32(info[12])>>4
	if sampleRate == 0 {
		return 0
	}
	totalSamples := uint64(info[13]&0x0f)<<32 |
		uint64(info[14])<<24 |
		uint64(info[15])<<16 |
		uint64(info[16])<<8 |
		uint64(info[17])
	if totalSamples == 0 {
		return 0
	}
	// Evita desbordamientos en 32 bits calculando por segundos y resto.
	seconds := totalSamples / uint64(sampleRate)
	remainder := totalSamples % uint64(sampleRate)
	frac := time.Duration(remainder) * time.Second / time.Duration(sampleRate)
	return time.Duration(seconds)*time.Second + frac
}

// mp3Duration estima la duración de un MP3 leyendo solo cabeceras:
// Xing/Info/VBRI si existen; si no, CBR a partir del bitrate del primer frame.
func mp3Duration(f *os.File, size int64) time.Duration {
	if size <= 0 {
		return 0
	}
	audioStart := int64(0)
	head := make([]byte, 10)
	if n, err := f.ReadAt(head, 0); err == nil && n == 10 && string(head[:3]) == "ID3" {
		tagSize := int64(head[6]&0x7f)<<21 | int64(head[7]&0x7f)<<14 | int64(head[8]&0x7f)<<7 | int64(head[9]&0x7f)
		audioStart = 10 + tagSize
		if head[5]&0x10 != 0 { // footer presente
			audioStart += 10
		}
		if audioStart >= size {
			return 0
		}
	}

	windowSize := int64(64 * 1024)
	if size-audioStart < windowSize {
		windowSize = size - audioStart
	}
	buf := make([]byte, windowSize)
	n, _ := f.ReadAt(buf, audioStart)
	buf = buf[:n]

	for i := 0; i+4 <= len(buf); i++ {
		if buf[i] != 0xFF || buf[i+1]&0xE0 != 0xE0 {
			continue
		}
		h := parseMP3Header(buf[i : i+4])
		if !h.valid {
			continue
		}
		// Detectar cabecera Xing/Info o VBRI dentro del primer frame.
		sideInfo := 32
		if h.version == 1 {
			if h.mono {
				sideInfo = 17
			}
		} else if h.mono {
			sideInfo = 9
		}
		frameAt := audioStart + int64(i)
		probe := make([]byte, 64)
		probeN, _ := f.ReadAt(probe, frameAt+4+int64(sideInfo))
		probe = probe[:probeN]

		if len(probe) >= 12 && (string(probe[:4]) == "Xing" || string(probe[:4]) == "Info") {
			flags := binary.LittleEndian.Uint32(probe[4:8])
			if flags&1 != 0 && len(probe) >= 12 {
				frames := binary.LittleEndian.Uint32(probe[8:12])
				if frames > 0 {
					return time.Duration(frames) * time.Duration(h.samplesPerFrame) * time.Second / time.Duration(h.sampleRate)
				}
			}
		}
		vbri := make([]byte, 32)
		vbriN, _ := f.ReadAt(vbri, frameAt+4+32)
		if vbriN >= 18 && string(vbri[:4]) == "VBRI" {
			frames := binary.BigEndian.Uint32(vbri[14:18])
			if frames > 0 {
				return time.Duration(frames) * time.Duration(h.samplesPerFrame) * time.Second / time.Duration(h.sampleRate)
			}
		}

		audioEnd := size
		if audioEnd-audioStart > 128 {
			tail := make([]byte, 3)
			if _, err := f.ReadAt(tail, audioEnd-128); err == nil && string(tail) == "TAG" {
				audioEnd -= 128
			}
		}
		audioBytes := audioEnd - frameAt
		if audioBytes <= 0 || h.bitrate <= 0 {
			return 0
		}
		return time.Duration(audioBytes*8*1000/int64(h.bitrate)) * time.Millisecond
	}
	return 0
}

type mp3Header struct {
	valid           bool
	version         int // 1, 2 o 25
	bitrate         int // bits por segundo
	sampleRate      int
	samplesPerFrame int
	mono            bool
}

var (
	mp3BitrateV1L3 = [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}
	mp3BitrateV2L3 = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}
	mp3SampleRates = map[int][3]int{
		1:  {44100, 48000, 32000},
		2:  {22050, 24000, 16000},
		25: {11025, 12000, 8000},
	}
)

func parseMP3Header(b []byte) mp3Header {
	if len(b) < 4 || b[0] != 0xFF || b[1]&0xE0 != 0xE0 {
		return mp3Header{}
	}
	versionBits := (b[1] >> 3) & 0x03
	if versionBits == 1 {
		return mp3Header{}
	}
	layerBits := (b[1] >> 1) & 0x03
	if layerBits != 1 { // solo MPEG Layer III
		return mp3Header{}
	}
	version := 25
	if versionBits == 3 {
		version = 1
	} else if versionBits == 2 {
		version = 2
	}
	bitrateIdx := int(b[2] >> 4)
	if bitrateIdx == 0 || bitrateIdx == 15 {
		return mp3Header{}
	}
	srIdx := int((b[2] >> 2) & 0x03)
	if srIdx == 3 {
		return mp3Header{}
	}
	bitrates := mp3BitrateV2L3
	if version == 1 {
		bitrates = mp3BitrateV1L3
	}
	sampleRate := mp3SampleRates[version][srIdx]
	spf := 576
	if version == 1 {
		spf = 1152
	}
	return mp3Header{
		valid:           true,
		version:         version,
		bitrate:         bitrates[bitrateIdx] * 1000,
		sampleRate:      sampleRate,
		samplesPerFrame: spf,
		mono:            ((b[3] >> 6) & 0x03) == 3,
	}
}

// oggDuration estima la duración Vorbis con el sample rate del paquete de
// identificación y el granule position de la última página Ogg.
func oggDuration(f *os.File, size int64) time.Duration {
	if size <= 0 {
		return 0
	}
	firstLen := int64(4096)
	if size < firstLen {
		firstLen = size
	}
	first := make([]byte, firstLen)
	n, _ := f.ReadAt(first, 0)
	first = first[:n]
	idx := bytes.Index(first, []byte{0x01, 'v', 'o', 'r', 'b', 'i', 's'})
	if idx < 0 || idx+16 > len(first) {
		return 0
	}
	sampleRate := binary.LittleEndian.Uint32(first[idx+12 : idx+16])
	if sampleRate == 0 {
		return 0
	}

	tailLen := int64(64 * 1024)
	if size < tailLen {
		tailLen = size
	}
	tail := make([]byte, tailLen)
	tn, _ := f.ReadAt(tail, size-tailLen)
	tail = tail[:tn]
	pos := bytes.LastIndex(tail, []byte("OggS"))
	if pos < 0 || pos+14 > len(tail) {
		return 0
	}
	granule := binary.LittleEndian.Uint64(tail[pos+6 : pos+14])
	if granule == 0 {
		return 0
	}
	return time.Duration(granule) * time.Second / time.Duration(sampleRate)
}
