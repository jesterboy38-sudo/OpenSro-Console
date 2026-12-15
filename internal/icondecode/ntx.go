/*
===========================================================================

ntx.go - decode OpenSRO's published item-icon format into an image

OpenSRO's client-next build publishes every game-archive image (icons
included) as an ".texture" file: a small "NTX1" header wrapping either raw
BGRA pixels or a standard S3TC/DXT-compressed block grid (DXT1/DXT3/DXT5 -
the same block compression used across countless game engines and texture
tools; nothing proprietary to OpenSRO). The exact container layout is
documented in OpenSRO's own scripts/core/native_texture.py, which this
file is the read-side counterpart of, in Go, stdlib only: top mip level
only (good enough for a ~32-64px picker thumbnail), no DXT2/BC2 handling
(that source format is normalized to DXT3 by OpenSRO's own build before
it ever reaches an NTX container, per that script's BLOCK_FORMATS table).

===========================================================================
*/
package icondecode

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
)

const (
	ntxMagic       = 0x3158544E // "NTX1", little-endian
	ntxHeaderBytes = 20         // 5 little-endian uint32: magic, width, height, code, levelCount

	fmtA8R8G8B8 = 21
	fmtDXT1     = 0x31545844 // "DXT1"
	fmtDXT3     = 0x33545844 // "DXT3"
	fmtDXT5     = 0x35545844 // "DXT5"

	colorBlockBytes = 8  // DXT1: 4 bytes of 2 RGB565 colors + 4 bytes of indices
	alphaBlockBytes = 16 // DXT3/DXT5: 8 bytes of alpha + 8 bytes of color block
)

// Decode reads an OpenSRO NTX (".texture") payload and returns its top
// mip level as an image.Image.
func Decode(payload []byte) (image.Image, error) {
	if len(payload) < ntxHeaderBytes {
		return nil, fmt.Errorf("ntx: payload too short (%d bytes)", len(payload))
	}
	magic := binary.LittleEndian.Uint32(payload[0:4])
	if magic != ntxMagic {
		return nil, fmt.Errorf("ntx: bad magic %#x", magic)
	}
	width := int(binary.LittleEndian.Uint32(payload[4:8]))
	height := int(binary.LittleEndian.Uint32(payload[8:12]))
	code := binary.LittleEndian.Uint32(payload[12:16])
	// payload[16:20] is the level count; only the top level is decoded.
	if width <= 0 || height <= 0 || width > 8192 || height > 8192 {
		return nil, fmt.Errorf("ntx: implausible size %dx%d", width, height)
	}
	body := payload[ntxHeaderBytes:]

	switch code {
	case fmtA8R8G8B8:
		return decodeBGRA(body, width, height)
	case fmtDXT1:
		return decodeDXT(body, width, height, alphaNone)
	case fmtDXT3:
		return decodeDXT(body, width, height, alphaExplicit4Bit)
	case fmtDXT5:
		return decodeDXT(body, width, height, alphaInterpolated)
	default:
		return nil, fmt.Errorf("ntx: unsupported format code %#x", code)
	}
}

// alphaMode distinguishes the three DXT alpha encodings. DXT3 and DXT5
// share the same block byte count and color-block layout - only this
// decides how their bytes are read - so it must be threaded through
// explicitly rather than inferred from blockBytes (which is identical
// for both).
type alphaMode int

const (
	alphaNone         alphaMode = iota // DXT1: no separate alpha block
	alphaExplicit4Bit                  // DXT3: 16 explicit 4-bit alpha values
	alphaInterpolated                  // DXT5: 2 reference alphas + interpolation
)

// decodeBGRA reads one level of raw BGRA8 pixels (OpenSRO's uncompressed
// NTX format - "BGRA as stored", per native_texture.py).
func decodeBGRA(body []byte, width, height int) (image.Image, error) {
	need := width * height * 4
	if len(body) < need {
		return nil, fmt.Errorf("ntx: BGRA body too short (need %d, have %d)", need, len(body))
	}
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i := 0; i < width*height; i++ {
		b, g, r, a := body[i*4], body[i*4+1], body[i*4+2], body[i*4+3]
		img.Pix[i*4+0] = r
		img.Pix[i*4+1] = g
		img.Pix[i*4+2] = b
		img.Pix[i*4+3] = a
	}
	return img, nil
}

// decodeDXT decodes a DXT1/DXT3/DXT5 block grid into an RGBA image.
func decodeDXT(body []byte, width, height int, mode alphaMode) (image.Image, error) {
	blockBytes := colorBlockBytes
	if mode != alphaNone {
		blockBytes = alphaBlockBytes
	}
	blocksWide := (width + 3) / 4
	blocksHigh := (height + 3) / 4
	need := blocksWide * blocksHigh * blockBytes
	if len(body) < need {
		return nil, fmt.Errorf("ntx: DXT body too short (need %d, have %d)", need, len(body))
	}
	img := image.NewNRGBA(image.Rect(0, 0, width, height))

	for by := 0; by < blocksHigh; by++ {
		for bx := 0; bx < blocksWide; bx++ {
			block := body[(by*blocksWide+bx)*blockBytes : (by*blocksWide+bx+1)*blockBytes]

			var alpha [16]uint8
			var colorBlock []byte
			switch mode {
			case alphaExplicit4Bit:
				colorBlock = block[8:16]
				alpha = decodeDXT3Alpha(block[0:8])
			case alphaInterpolated:
				colorBlock = block[8:16]
				alpha = decodeDXT5Alpha(block[0:8])
			default:
				colorBlock = block[0:8]
				for i := range alpha {
					alpha[i] = 255
				}
			}

			palette, transparentOnThird := decodeColorBlock(colorBlock, mode == alphaNone)
			indices := binary.LittleEndian.Uint32(colorBlock[4:8])

			for py := 0; py < 4; py++ {
				y := by*4 + py
				if y >= height {
					continue
				}
				for px := 0; px < 4; px++ {
					x := bx*4 + px
					if x >= width {
						continue
					}
					pixelIndex := py*4 + px
					idx := (indices >> (2 * uint(pixelIndex))) & 0x3
					c := palette[idx]
					a := alpha[pixelIndex]
					if transparentOnThird && idx == 3 {
						a = 0
					}
					offset := img.PixOffset(x, y)
					img.Pix[offset+0] = c.R
					img.Pix[offset+1] = c.G
					img.Pix[offset+2] = c.B
					img.Pix[offset+3] = a
				}
			}
		}
	}
	return img, nil
}

// decodeDXT3Alpha reads 16 explicit 4-bit alpha values, widened to 8-bit
// by nibble repetition (0xA -> 0xAA), per pixel in row-major order.
func decodeDXT3Alpha(block []byte) [16]uint8 {
	var out [16]uint8
	for i := 0; i < 8; i++ {
		lo := block[i] & 0x0F
		hi := block[i] >> 4
		out[i*2] = lo | (lo << 4)
		out[i*2+1] = hi | (hi << 4)
	}
	return out
}

// decodeDXT5Alpha reads two 8-bit reference alphas plus 16 3-bit indices
// (48 bits packed little-endian across 6 bytes) and interpolates the
// 8-value or 6-value-plus-0/255 palette the DXT5 spec defines.
func decodeDXT5Alpha(block []byte) [16]uint8 {
	a0, a1 := block[0], block[1]
	var palette [8]uint8
	palette[0], palette[1] = a0, a1
	if a0 > a1 {
		for i := 1; i <= 6; i++ {
			palette[1+i] = uint8((int(a0)*(7-i) + int(a1)*i) / 7)
		}
	} else {
		for i := 1; i <= 4; i++ {
			palette[1+i] = uint8((int(a0)*(5-i) + int(a1)*i) / 5)
		}
		palette[6] = 0
		palette[7] = 255
	}

	// 16 x 3-bit indices, packed little-endian across the 6 index bytes.
	var bits uint64
	for i := 0; i < 6; i++ {
		bits |= uint64(block[2+i]) << (8 * uint(i))
	}
	var out [16]uint8
	for i := 0; i < 16; i++ {
		idx := (bits >> (3 * uint(i))) & 0x7
		out[i] = palette[idx]
	}
	return out
}

// decodeColorBlock reads the two RGB565 reference colors and builds the
// 4-color palette DXT defines: a straight 1/3-2/3 interpolation when
// c0 > c1, or (for DXT1 only, when oneBitAlpha is set) a 3-color-plus-
// transparent palette when c0 <= c1. transparentOnThird reports whether
// index 3 means "transparent" rather than a real color (DXT1 only).
func decodeColorBlock(block []byte, oneBitAlpha bool) (palette [4]color.NRGBA, transparentOnThird bool) {
	c0 := binary.LittleEndian.Uint16(block[0:2])
	c1 := binary.LittleEndian.Uint16(block[2:4])
	palette[0] = rgb565(c0)
	palette[1] = rgb565(c1)
	if c0 > c1 || !oneBitAlpha {
		palette[2] = lerpColor(palette[0], palette[1], 1, 3)
		palette[3] = lerpColor(palette[0], palette[1], 2, 3)
		return palette, false
	}
	palette[2] = lerpColor(palette[0], palette[1], 1, 2)
	palette[3] = color.NRGBA{}
	return palette, true
}

// rgb565 widens a 16-bit RGB565 value to 8-bit-per-channel by bit
// replication (the same rule OpenSRO's own native_texture.py documents
// for packed formats): 5 bits -> 8 by repeating the top 3, 6 bits -> 8
// by repeating the top 2.
func rgb565(v uint16) color.NRGBA {
	r5 := uint8(v >> 11 & 0x1F)
	g6 := uint8(v >> 5 & 0x3F)
	b5 := uint8(v & 0x1F)
	return color.NRGBA{
		R: r5<<3 | r5>>2,
		G: g6<<2 | g6>>4,
		B: b5<<3 | b5>>2,
		A: 255,
	}
}

func lerpColor(a, b color.NRGBA, num, den int) color.NRGBA {
	return color.NRGBA{
		R: uint8((int(a.R)*(den-num) + int(b.R)*num) / den),
		G: uint8((int(a.G)*(den-num) + int(b.G)*num) / den),
		B: uint8((int(a.B)*(den-num) + int(b.B)*num) / den),
		A: 255,
	}
}
