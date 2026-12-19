package downloadtrack

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/dlcuy22/tag"
)

const (
	ebmlIDVoid       = 0xEC
	ebmlIDCRC32      = 0xBF
	idEBML           = 0x1A45DFA3
	idSegment        = 0x18538067
	idInfo           = 0x1549A966
	idTracks         = 0x1654AE6B
	idTrackEntry     = 0xAE
	idTrackNumber    = 0xD7
	idTrackType      = 0x83
	idCodecID        = 0x86
	idCodecPrivate   = 0x63A2
	idCodecDelay     = 0x56AA
	idCluster        = 0x1F43B675
	idTimestamp      = 0xE7
	idSimpleBlock    = 0xA3
	idBlockGroup     = 0xA0
	idBlock          = 0xA1
	idDiscardPadding = 0x75A2
	idCues           = 0x1C53BB6B
	idSeekHead       = 0x114D9B74
)

type webmOpusStream struct {
	opusHead       []byte
	packets        [][]byte
	discardSamples int64
}

// remuxWebMToOpus extracts Opus packets from srcPath and writes an Ogg Opus
// file at dstPath with Vorbis comments and embedded cover art.
func remuxWebMToOpus(srcPath, dstPath string, meta TrackMeta) error {
	f, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer f.Close()

	stream, err := parseWebMOpus(f)
	if err != nil {
		return err
	}

	out, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer func() {
		if out != nil {
			_ = out.Close()
		}
	}()

	bw := bufio.NewWriterSize(out, 64*1024)
	if err := writeOggOpus(bw, stream, meta); err != nil {
		return err
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	err = out.Close()
	out = nil

	return err
}

func parseWebMOpus(f *os.File) (webmOpusStream, error) {
	info, err := f.Stat()
	if err != nil {
		return webmOpusStream{}, err
	}
	fileSize := info.Size()

	off := int64(0)
	var segStart, segEnd int64
	foundSeg := false
	for off < fileSize {
		id, dOff, size, unknown, next, err := readEBMLHeaderAt(f, off, fileSize)
		if err != nil {
			return webmOpusStream{}, err
		}
		if id == idSegment {
			segStart = dOff
			segEnd = next
			if unknown || segEnd > fileSize {
				segEnd = fileSize
			}
			foundSeg = true
			break
		}
		if unknown || next <= off {
			return webmOpusStream{}, errors.New("downloadtrack: malformed webm header")
		}
		_ = size
		off = next
	}
	if !foundSeg {
		return webmOpusStream{}, errors.New("downloadtrack: missing webm segment")
	}

	var (
		trackNum     uint64
		opusHead     []byte
		codecDelayNs uint64
		channels     = byte(2)
		preSkip      uint16
		packets      [][]byte
		lastDiscard  int64
	)

	off = segStart
	for off < segEnd {
		id, dOff, _, unknown, next, err := readEBMLHeaderAt(f, off, segEnd)
		if err != nil {
			return webmOpusStream{}, err
		}
		switch id {
		case idTracks:
			if unknown || next > segEnd {
				return webmOpusStream{}, errors.New("downloadtrack: truncated webm tracks")
			}
			buf := make([]byte, next-dOff)
			if _, err := io.ReadFull(io.NewSectionReader(f, dOff, next-dOff), buf); err != nil {
				return webmOpusStream{}, err
			}
			tn, ch, priv, delay, err := parseOpusTrack(buf)
			if err != nil {
				return webmOpusStream{}, err
			}
			if tn != 0 {
				trackNum = tn
				channels = ch
				opusHead = priv
				codecDelayNs = delay
			}
		case idCluster:
			if trackNum == 0 {
				return webmOpusStream{}, errors.New("downloadtrack: webm stream has no A_OPUS track")
			}
			clEnd := next
			if unknown || clEnd > segEnd {
				clEnd = segEnd
			}
			usedEnd, clPackets, discardNs, err := parseWebMCluster(f, dOff, clEnd, trackNum)
			if err != nil {
				return webmOpusStream{}, err
			}
			packets = append(packets, clPackets...)
			if len(clPackets) > 0 {
				lastDiscard = discardNs
			}
			if unknown {
				next = usedEnd
			}
		}
		if next <= off {
			break
		}
		off = next
	}

	if trackNum == 0 || len(packets) == 0 {
		return webmOpusStream{}, errors.New("downloadtrack: webm contains no opus packets")
	}
	if len(opusHead) >= 19 && string(opusHead[:8]) == "OpusHead" {
		preSkip = binary.LittleEndian.Uint16(opusHead[10:12])
		if preSkip == 0 && codecDelayNs > 0 {
			ps := uint64(codecDelayNs) * 48000 / 1_000_000_000
			copied := append([]byte(nil), opusHead...)
			binary.LittleEndian.PutUint16(copied[10:12], uint16(ps))
			opusHead = copied
		}
	} else {
		if codecDelayNs > 0 {
			preSkip = uint16(codecDelayNs * 48000 / 1_000_000_000)
		}
		opusHead = makeOpusHead(channels, preSkip)
	}

	var discardSamples int64
	if lastDiscard > 0 {
		discardSamples = lastDiscard * 48000 / 1_000_000_000
	}

	return webmOpusStream{
		opusHead:       opusHead,
		packets:        packets,
		discardSamples: discardSamples,
	}, nil
}

func makeOpusHead(channels byte, preSkip uint16) []byte {
	if channels < 1 || channels > 2 {
		channels = 2
	}
	head := make([]byte, 19)
	copy(head[:8], "OpusHead")
	head[8] = 1
	head[9] = channels
	binary.LittleEndian.PutUint16(head[10:12], preSkip)
	binary.LittleEndian.PutUint32(head[12:16], 48000)

	return head
}

func parseOpusTrack(body []byte) (trackNum uint64, ch byte, codecPriv []byte, codecDelay uint64, err error) {
	ch = 2
	off := int64(0)
	end := int64(len(body))
	for off < end {
		id, dOff, size, unknown, next, herr := readEBMLHeaderSlice(body, off, end)
		if herr != nil {
			return 0, 0, nil, 0, herr
		}
		if unknown || next > end {
			break
		}
		if id == idTrackEntry {
			sub := body[dOff:next]
			tn, tt, cid, priv, delay := parseTrackEntry(sub)
			if cid == "A_OPUS" && (tt == 2 || tt == 0) && tn != 0 {
				if len(priv) >= 10 {
					ch = priv[9]
				}
				return tn, ch, priv, delay, nil
			}
		}
		_ = size
		off = next
	}

	return 0, 0, nil, 0, nil
}

func parseTrackEntry(body []byte) (trackNum, trackType uint64, codecID string, priv []byte, delay uint64) {
	off := int64(0)
	end := int64(len(body))
	for off < end {
		id, dOff, _, unknown, next, err := readEBMLHeaderSlice(body, off, end)
		if err != nil || unknown || next > end {
			break
		}
		val := body[dOff:next]
		switch id {
		case idTrackNumber:
			trackNum = readBEUint(val)
		case idTrackType:
			trackType = readBEUint(val)
		case idCodecID:
			codecID = strings.TrimRight(string(val), "\x00")
		case idCodecPrivate:
			priv = append([]byte(nil), val...)
		case idCodecDelay:
			delay = readBEUint(val)
		}
		off = next
	}

	return trackNum, trackType, codecID, priv, delay
}

func parseWebMCluster(f *os.File, start, limit int64, wantTrack uint64) (int64, [][]byte, int64, error) {
	var packets [][]byte
	var lastDiscard int64
	off := start
	for off < limit {
		id, dOff, _, unknown, next, err := readEBMLHeaderAt(f, off, limit)
		if err != nil {
			return off, nil, 0, err
		}
		switch id {
		case idTimestamp, ebmlIDVoid, ebmlIDCRC32:
			if unknown || next <= off {
				return off, packets, lastDiscard, nil
			}
			off = next
			continue
		case idSimpleBlock:
			if unknown || next > limit {
				return off, nil, 0, errors.New("downloadtrack: truncated SimpleBlock")
			}
			buf := make([]byte, next-dOff)
			if _, err := io.ReadFull(io.NewSectionReader(f, dOff, next-dOff), buf); err != nil {
				return off, nil, 0, err
			}
			tn, pkts, err := unpackWebMBlock(buf)
			if err != nil {
				return off, nil, 0, err
			}
			if tn == wantTrack {
				packets = append(packets, pkts...)
				lastDiscard = 0
			}
		case idBlockGroup:
			if unknown || next > limit {
				return off, nil, 0, errors.New("downloadtrack: truncated BlockGroup")
			}
			buf := make([]byte, next-dOff)
			if _, err := io.ReadFull(io.NewSectionReader(f, dOff, next-dOff), buf); err != nil {
				return off, nil, 0, err
			}
			tn, pkts, discard, err := unpackBlockGroup(buf)
			if err != nil {
				return off, nil, 0, err
			}
			if tn == wantTrack {
				packets = append(packets, pkts...)
				lastDiscard = discard
			}
		default:
			// An unknown-size Cluster ends when the next top-level Segment element starts.
			if id == idCluster || id == idCues || id == idSeekHead || id == idInfo || id == idTracks {
				return off, packets, lastDiscard, nil
			}
			if unknown || next <= off {
				return off, packets, lastDiscard, nil
			}
		}
		off = next
	}

	return off, packets, lastDiscard, nil
}

func unpackBlockGroup(body []byte) (uint64, [][]byte, int64, error) {
	var (
		tn      uint64
		pkts    [][]byte
		discard int64
	)
	off := int64(0)
	end := int64(len(body))
	for off < end {
		id, dOff, _, unknown, next, err := readEBMLHeaderSlice(body, off, end)
		if err != nil || unknown || next > end {
			break
		}
		val := body[dOff:next]
		switch id {
		case idBlock:
			var berr error
			tn, pkts, berr = unpackWebMBlock(val)
			if berr != nil {
				return 0, nil, 0, berr
			}
		case idDiscardPadding:
			discard = readBEInt(val)
		}
		off = next
	}

	return tn, pkts, discard, nil
}

func unpackWebMBlock(b []byte) (uint64, [][]byte, error) {
	trackNum, w, unknown, err := readEBMLVintSlice(b, 0)
	if err != nil || unknown {
		return 0, nil, errors.New("downloadtrack: bad block track vint")
	}
	if w+3 > len(b) {
		return 0, nil, errors.New("downloadtrack: truncated block header")
	}
	flags := b[w+2]
	lacing := (flags >> 1) & 0x03
	rest := b[w+3:]

	pkts, err := splitBlockLacing(lacing, rest)
	return trackNum, pkts, err
}

func splitBlockLacing(lacing byte, body []byte) ([][]byte, error) {
	if lacing == 0 {
		if len(body) == 0 {
			return nil, nil
		}
		return [][]byte{append([]byte(nil), body...)}, nil
	}
	if len(body) < 1 {
		return nil, errors.New("downloadtrack: truncated lacing header")
	}
	frames := int(body[0]) + 1
	rest := body[1:]
	if frames == 1 {
		return [][]byte{append([]byte(nil), rest...)}, nil
	}
	sizes := make([]int, frames)
	switch lacing {
	case 1:
		for i := range frames - 1 {
			var sz int
			for {
				if len(rest) == 0 {
					return nil, errors.New("downloadtrack: truncated xiph lacing")
				}
				v := rest[0]
				rest = rest[1:]
				sz += int(v)
				if v < 255 {
					break
				}
			}
			sizes[i] = sz
		}
	case 2:
		if len(rest)%frames != 0 {
			return nil, errors.New("downloadtrack: invalid fixed lacing")
		}
		each := len(rest) / frames
		for i := range frames {
			sizes[i] = each
		}
		rest = nil
	case 3:
		first, w, unknown, err := readEBMLVintSlice(rest, 0)
		if err != nil || unknown {
			return nil, errors.New("downloadtrack: bad ebml lacing size")
		}
		rest = rest[w:]
		prev := int64(first)
		sizes[0] = int(prev)
		for i := 1; i < frames-1; i++ {
			raw, sw, u, serr := readEBMLVintSlice(rest, 0)
			if serr != nil || u {
				return nil, errors.New("downloadtrack: bad ebml lacing delta")
			}
			rest = rest[sw:]
			prev += signExtendEBMLDelta(raw, sw)
			if prev < 0 {
				return nil, errors.New("downloadtrack: negative ebml frame size")
			}
			sizes[i] = int(prev)
		}
	}
	if lacing != 2 {
		used := 0
		for i := range frames - 1 {
			used += sizes[i]
		}
		if used > len(rest) {
			return nil, errors.New("downloadtrack: lacing exceeds block size")
		}
		sizes[frames-1] = len(rest) - used
	} else {
		rest = body[1:]
	}

	pkts := make([][]byte, 0, frames)
	off := 0
	for _, sz := range sizes {
		if off+sz > len(rest) {
			return nil, errors.New("downloadtrack: frame past block end")
		}
		if sz > 0 {
			pkts = append(pkts, append([]byte(nil), rest[off:off+sz]...))
		}
		off += sz
	}

	return pkts, nil
}

func signExtendEBMLDelta(raw uint64, width int) int64 {
	// Matroska lacing bias is 2^(7*width-1) - 1.
	bias := (uint64(1) << (7*width - 1)) - 1
	return int64(raw) - int64(bias)
}

func writeOggOpus(w io.Writer, st webmOpusStream, meta TrackMeta) error {
	const serial = uint32(1)
	ow := tag.NewOggWriter(w)

	if err := ow.WritePacket(0x02, 0, 0, 0, serial, st.opusHead); err != nil {
		return err
	}
	opusTags := tag.EncodeVorbisCommentPacket([]byte("OpusTags"), "molow", nil, trackMetaToTags(meta), tag.WriteOverwrite, true)
	if err := ow.WritePacket(0, 0, 0, 0, serial, opusTags); err != nil {
		return err
	}

	var (
		granule    int64
		prevGran   int64
		pageLacing []byte
		pageBody   []byte
		pagePkgs   int
	)
	flushAudio := func(eos bool) error {
		if len(pageLacing) == 0 && !eos {
			return nil
		}
		flags := byte(0)
		g := granule
		if eos {
			flags |= 0x04
			if st.discardSamples > 0 && g-st.discardSamples > prevGran {
				g -= st.discardSamples
			}
		}
		err := ow.WritePage(flags, uint64(g), serial, pageLacing, pageBody)
		prevGran = g
		pageLacing = pageLacing[:0]
		pageBody = pageBody[:0]
		pagePkgs = 0
		return err
	}

	for i, pkt := range st.packets {
		isLast := i == len(st.packets)-1
		samples := opusPacketSamples48(pkt)
		if samples <= 0 {
			samples = 960
		}

		var segs []byte
		rem := len(pkt)
		for rem >= 255 {
			segs = append(segs, 255)
			rem -= 255
		}
		segs = append(segs, byte(rem))

		if len(segs) > 255 {
			if err := flushAudio(false); err != nil {
				return err
			}
			granule += int64(samples)
			endFlags := byte(0)
			if isLast {
				endFlags = 0x04
			}
			g := granule
			if isLast && st.discardSamples > 0 && g-st.discardSamples > prevGran {
				g -= st.discardSamples
			}
			if err := ow.WritePacket(0, endFlags, uint64(g), uint64(prevGran), serial, pkt); err != nil {
				return err
			}
			prevGran = g
			continue
		}

		if len(pageLacing)+len(segs) > 255 || len(pageBody)+len(pkt) > 32*1024 || pagePkgs >= 25 {
			if err := flushAudio(false); err != nil {
				return err
			}
		}
		granule += int64(samples)
		pageLacing = append(pageLacing, segs...)
		pageBody = append(pageBody, pkt...)
		pagePkgs++

		if isLast {
			if err := flushAudio(true); err != nil {
				return err
			}
		}
	}

	return nil
}

func opusPacketSamples48(pkt []byte) int {
	if len(pkt) < 1 {
		return -1
	}
	toc := pkt[0]
	var perFrame int
	switch {
	case toc&0x80 != 0:
		perFrame = (48000 << ((toc >> 3) & 0x3)) / 400
	case toc&0x60 == 0x60:
		if toc&0x08 != 0 {
			perFrame = 48000 / 50
		} else {
			perFrame = 48000 / 100
		}
	default:
		frame := (toc >> 3) & 0x3
		if frame == 3 {
			perFrame = 48000 * 60 / 1000
		} else {
			perFrame = (48000 << frame) / 100
		}
	}
	frames := 1
	switch toc & 0x3 {
	case 1, 2:
		frames = 2
	case 3:
		if len(pkt) < 2 {
			return -1
		}
		frames = int(pkt[1] & 0x3F)
	}
	samples := frames * perFrame
	if samples <= 0 || samples > 120*48 {
		return -1
	}

	return samples
}

func readEBMLHeaderAt(f *os.File, off, limit int64) (id uint32, dOff int64, size uint64, unknown bool, next int64, err error) {
	if off >= limit {
		return 0, 0, 0, false, 0, io.EOF
	}
	avail := min(int64(16), limit-off)
	var hdr [16]byte
	if _, err := io.ReadFull(io.NewSectionReader(f, off, avail), hdr[:avail]); err != nil {
		return 0, 0, 0, false, 0, err
	}
	id, dOff, size, unknown, next, err = readEBMLHeaderSlice(hdr[:avail], 0, avail)
	if err != nil {
		return 0, 0, 0, false, 0, err
	}
	dOff += off
	if unknown {
		next = limit
	} else {
		next += off
	}
	return id, dOff, size, unknown, next, nil
}

func readEBMLHeaderSlice(b []byte, off, limit int64) (id uint32, dOff int64, size uint64, unknown bool, next int64, err error) {
	id, iw, err := readEBMLIDSlice(b[off:limit])
	if err != nil {
		return 0, 0, 0, false, 0, err
	}
	sz, sw, unknown, err := readEBMLVintSlice(b[off+int64(iw):limit], 0)
	if err != nil {
		return 0, 0, 0, false, 0, err
	}
	dOff = off + int64(iw) + int64(sw)
	if unknown {
		return id, dOff, 0, true, limit, nil
	}
	return id, dOff, sz, false, dOff + int64(sz), nil
}

func readEBMLIDSlice(b []byte) (uint32, int, error) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0, errors.New("downloadtrack: invalid ebml id")
	}
	w := 1
	mask := byte(0x80)
	for b[0]&mask == 0 {
		mask >>= 1
		w++
		if w > 4 {
			return 0, 0, errors.New("downloadtrack: oversized ebml id")
		}
	}
	if len(b) < w {
		return 0, 0, errors.New("downloadtrack: truncated ebml id")
	}
	var id uint32
	for i := range w {
		id = id<<8 | uint32(b[i])
	}
	return id, w, nil
}

func readEBMLVintSlice(b []byte, off int) (uint64, int, bool, error) {
	if off >= len(b) || b[off] == 0 {
		return 0, 0, false, errors.New("downloadtrack: invalid ebml vint")
	}
	first := b[off]
	w := 1
	mask := byte(0x80)
	for first&mask == 0 {
		mask >>= 1
		w++
		if w > 8 {
			return 0, 0, false, errors.New("downloadtrack: oversized ebml vint")
		}
	}
	if off+w > len(b) {
		return 0, 0, false, errors.New("downloadtrack: truncated ebml vint")
	}
	val := uint64(first & (mask - 1))
	allOnes := val == uint64(mask-1)
	for i := 1; i < w; i++ {
		val = val<<8 | uint64(b[off+i])
		if b[off+i] != 0xFF {
			allOnes = false
		}
	}
	return val, w, allOnes, nil
}

func readBEUint(b []byte) uint64 {
	var v uint64
	for _, x := range b {
		v = v<<8 | uint64(x)
	}
	return v
}

func readBEInt(b []byte) int64 {
	if len(b) == 0 {
		return 0
	}
	u := readBEUint(b)
	shift := uint(64 - len(b)*8)
	return int64(u<<shift) >> shift
}
