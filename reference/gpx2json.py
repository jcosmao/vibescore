#!/usr/bin/env python3
"""Convert a Guitar Pro file into a structured song-sheet JSON.

Usage:
    python3 gpx2json.py SONG.gpx [-o out.json] [--gpif]

Handles the common Guitar Pro containers:
    * GP6  .gpx  -> BCFZ (compressed) or BCFS (uncompressed) filesystem
    * GP7+ .gp   -> ZIP archive holding Content/score.gpif
    * raw         score.gpif XML

Output JSON:
    metadata, chords (notes + fretboard diagram), sections (per-bar chords),
    lyrics (each line annotated with chord changes at syllable char offsets).

Chord<->syllable alignment is done on an absolute musical timeline (each beat's
onset is computed from the rhythm grid and per-bar time signature), so chords
attach to the syllable nearest in time even across tempo/meter changes.
"""
import sys, os, json, re, struct, zipfile
import xml.etree.ElementTree as ET

# --------------------------------------------------------------------------- #
#  Container decoding: .gpx (BCFZ/BCFS), .gp (zip), raw gpif
# --------------------------------------------------------------------------- #
SECTOR = 0x1000

class _BitReader:
    def __init__(self, data, start_bit=0):
        self.data, self.pos = data, start_bit
    def bit(self):
        b = self.data[self.pos >> 3]
        v = (b >> (7 - (self.pos & 7))) & 1
        self.pos += 1
        return v
    def bits(self, n):            # MSB first
        v = 0
        for _ in range(n):
            v = (v << 1) | self.bit()
        return v
    def rbits(self, n):           # LSB first
        v = 0
        for i in range(n):
            v |= self.bit() << i
        return v

def _bcfz_decompress(data):
    expected = struct.unpack('<i', data[4:8])[0]
    br = _BitReader(data + b'\x00' * 8, start_bit=8 * 8)
    out = bytearray()
    max_bit = len(data) * 8
    while len(out) < expected and br.pos < max_bit:
        if br.bit():
            ws = br.bits(4)
            off = br.rbits(ws)
            cnt = br.rbits(ws)
            src = len(out) - off
            for i in range(min(cnt, off)):
                out.append(out[src + i])
        else:
            for _ in range(br.bits(2)):
                out.append(br.bits(8))
    return bytes(out)

def _bcfs_files(data):
    files = {}
    off = SECTOR
    rint = lambda o: struct.unpack('<i', data[o:o + 4])[0]
    while off + 0x98 < len(data):
        if rint(off + 4) == 2:                       # file entry marker
            name = data[off + 8:off + 8 + 127].split(b'\x00')[0].decode('latin-1')
            size = rint(off + 0x90)
            blob = bytearray()
            k = 0
            while True:
                blk = rint(off + 0x98 + 4 * k)
                if blk == 0:
                    break
                blob += data[blk * SECTOR: blk * SECTOR + SECTOR]
                k += 1
            stripped = blob.rstrip(b'\x00')
            files[name] = bytes(stripped if len(stripped) >= size else blob[:size])
        off += SECTOR
    return files

def read_gpif(path):
    """Return score.gpif XML bytes from any supported Guitar Pro file."""
    raw = open(path, 'rb').read()
    if raw[:4] == b'BCFZ':
        raw = _bcfz_decompress(raw)
    if raw[:4] == b'BCFS':
        files = _bcfs_files(raw)
        for cand in ('score.gpif', 'BinaryStylesheet'):
            if cand in files and cand == 'score.gpif':
                return files['score.gpif']
        # fall back to the largest file
        return max(files.values(), key=len)
    if raw[:2] == b'PK':                              # GP7/GP8 zip
        with zipfile.ZipFile(path) as z:
            for n in z.namelist():
                if n.endswith('score.gpif'):
                    return z.read(n)
            raise SystemExit('No score.gpif inside zip: ' + path)
    return raw                                        # assume raw gpif xml

# --------------------------------------------------------------------------- #
#  GPIF parsing
# --------------------------------------------------------------------------- #
BASE = {'Whole':4.0,'Half':2.0,'Quarter':1.0,'Eighth':0.5,
        '16th':0.25,'32nd':0.125,'64th':0.0625,'128th':0.03125}

def _text(el):
    return (el.text or '').strip() if el is not None else ''

def parse_gpif(xml_bytes):
    root = ET.fromstring(xml_bytes.lstrip(b'\x00'))
    def idx(tag):
        el = root.find(tag)
        return {e.get('id'): e for e in el} if el is not None else {}
    beats, voices, bars, notes, rhythms = (idx('Beats'), idx('Voices'),
                                           idx('Bars'), idx('Notes'), idx('Rhythms'))

    def duration(ref):
        r = rhythms[ref]
        d = BASE.get(_text(r.find('NoteValue')), 1.0)
        if r.find('AugmentationDot') is not None:
            n = int(r.find('AugmentationDot').get('count', '1'))
            d *= (2 - 0.5 ** n)
        tup = r.find('PrimaryTuplet')
        if tup is not None:
            d *= int(tup.get('den')) / int(tup.get('num'))
        return d

    _mb = root.find('MasterBars'); master_bars = list(_mb) if _mb is not None else []
    _tr = root.find('Tracks');     tracks = list(_tr) if _tr is not None else []
    track_names = [_text(t.find('Name')) for t in tracks]

    def bar_for(mb, pos):
        ids = (mb.findtext('Bars') or '').split()
        return bars.get(ids[pos]) if pos < len(ids) else None

    def voice_beats(bar):
        if bar is None:
            return []
        for vid in (bar.findtext('Voices') or '').split():
            if vid == '-1':
                continue
            v = voices.get(vid)
            if v is None:
                continue
            bl = (v.findtext('Beats') or '').split()
            if bl:
                return [beats[b] for b in bl]
        return []

    def bar_quarters(mb):
        sig = mb.findtext('Time') or '4/4'
        try:
            num, den = (int(x) for x in sig.split('/'))
            return num * (4.0 / den)
        except Exception:
            return 4.0

    # ---- pick the lyric track (track whose Lyrics carries real text) ----
    vocal_pos, lyric_lines = None, []
    for ti, tr in enumerate(tracks):
        ly = tr.find('.//Lyrics')
        if ly is None:
            continue
        txt = ' '.join(_text(l.find('Text')) for l in ly.findall('Line')).strip()
        if txt:
            vocal_pos = ti
            lyric_lines = [(l.findtext('Text') or '') for l in ly.findall('Line')]
            break

    # ---- pick the chord-bearing track (most <Chord> beat refs) ----
    def count_chords(pos):
        n = 0
        for mb in master_bars:
            for B in voice_beats(bar_for(mb, pos)):
                if B.find('Chord') is not None:
                    n += 1
        return n
    chord_counts = [(count_chords(ti), ti) for ti in range(len(tracks))]
    best = max(chord_counts) if chord_counts else (0, None)
    chord_pos = best[1] if best[0] > 0 else None

    # ---- chord dictionary (from the chord track's own DiagramCollection) ----
    def collect_chords(track_el):
        # name -> {frets:[low..high string, null=muted, 0=open], base_fret}
        out, by_id = {}, {}
        if track_el is None:
            return out, by_id
        for item in track_el.iter('Item'):
            ch = item.find('Chord')
            if ch is None:
                continue
            name = item.get('name')
            by_id[item.get('id')] = name
            diag = item.find('Diagram')
            if diag is not None:
                sc = int(diag.get('stringCount'))
                played = {int(f.get('string')): int(f.get('fret'))
                          for f in diag.findall('Fret')}
                out[name] = {'frets': [played.get(s) for s in range(sc)],
                             'base_fret': int(diag.get('baseFret'))}
            else:
                out.setdefault(name, {'frets': None, 'base_fret': 0})
        return out, by_id

    chords, chord_by_id = collect_chords(tracks[chord_pos] if chord_pos is not None else None)
    # if the chord track had no diagram items, fall back to any Item in the doc
    if not chords:
        chords, chord_by_id = collect_chords(root)

    # ---- absolute-time walks ----
    bar_start = []
    t = 0.0
    for mb in master_bars:
        bar_start.append(t)
        t += bar_quarters(mb)

    # vocal syllable beats
    syl_beats = []   # (onset, tie_dest, bar_index)
    if vocal_pos is not None:
        for bi, mb in enumerate(master_bars):
            t = bar_start[bi]
            for B in voice_beats(bar_for(mb, vocal_pos)):
                if B.findtext('Notes'):
                    tie_dest = any(
                        (notes[n].find('Tie') is not None and
                         notes[n].find('Tie').get('destination') == 'true')
                        for n in B.findtext('Notes').split())
                    syl_beats.append((t, tie_dest, bi))
                t += duration(B.find('Rhythm').get('ref'))

    # chord change events + per-bar chords
    chord_events, bar_chords = [], {}
    last = None
    if chord_pos is not None:
        for bi, mb in enumerate(master_bars):
            t = bar_start[bi]
            seq = []
            for B in voice_beats(bar_for(mb, chord_pos)):
                c = B.find('Chord')
                if c is not None:
                    nm = chord_by_id.get(_text(c))
                    if nm:
                        if not seq or seq[-1] != nm:
                            seq.append(nm)
                        if nm != last:
                            chord_events.append((t, nm))
                            last = nm
                t += duration(B.find('Rhythm').get('ref'))
            bar_chords[bi] = seq

    # ---- one lyric block with global char offsets, syllables tokenised ----
    block, syllables = '', []        # syllables: (global_offset, text)
    for line in lyric_lines:
        base = len(block)
        for m in re.finditer(r'[^\s-]+', line):
            syllables.append((base + m.start(), m.group(0)))
        block += line + '\n'

    # assign syllables to non-tie vocal beats -> beat index : (offset, bar)
    beat_to_syl, si = {}, 0
    for k, (onset, tie_dest, bar) in enumerate(syl_beats):
        if tie_dest:
            continue
        if si < len(syllables):
            beat_to_syl[k] = (syllables[si][0], bar)
            si += 1

    # Label chords above lyrics like a songbook grid. Each lyric line starts on
    # its "home" chord (the one sounding under most of the line) rather than the
    # brief chord under a pick-up note, then every chord *change* inside the line
    # is shown at the syllable where it happens. The active chord of a syllable
    # is the one whose region (onset .. next change) contains its time.
    import bisect
    from collections import Counter
    chord_onsets = [t for t, _ in chord_events]
    line_starts = [0] + [i + 1 for i, ch in enumerate(block) if ch == '\n']
    EPS = 0.25                                  # vocal-anticipation tolerance
    def active(onset):
        i = bisect.bisect_right(chord_onsets, onset + EPS) - 1
        return chord_events[i][1] if i >= 0 else None

    lines_syl = {}                              # line offset -> [(off, chord)]
    for off, onset in sorted((beat_to_syl[k][0], syl_beats[k][0]) for k in beat_to_syl):
        ls = line_starts[bisect.bisect_right(line_starts, off) - 1]
        lines_syl.setdefault(ls, []).append((off, active(onset)))

    placed = []                                 # (global_offset, chord)
    for items in lines_syl.values():
        seq = [(o, c) for o, c in items if c is not None]
        if not seq:
            continue
        home = Counter(c for _, c in seq).most_common(1)[0][0]
        # Put the home chord on the first syllable actually sounding under it
        # (skip leading pick-up syllables, whose chord belongs to the previous
        # phrase), then show every change after that. This keeps each chord above
        # the syllable where it is really played.
        prev = None
        for o, c in seq:
            if prev is None:
                if c == home:
                    placed.append((o, home))
                    prev = home
                continue                        # skip pick-up syllables before home
            if c != prev:
                placed.append((o, c))
                prev = c

    # ---- sections (structure) ----
    sections, cur = [], None
    for bi, mb in enumerate(master_bars):
        sec = mb.find('Section')
        name = _text(sec.find('Text')) if sec is not None else None
        if name or cur is None:
            cur = {'name': name or 'Start', 'start_bar': bi + 1, 'bars': [], 'lyrics': None}
            sections.append(cur)
        cur['bars'].append({'bar': bi + 1, 'chords': bar_chords.get(bi, [])})

    # ---- attach lyrics to each section, by the bar each syllable sits in ----
    import bisect
    sec_starts = [s['start_bar'] - 1 for s in sections]    # 0-based, ascending
    def section_index(bar):
        return max(0, bisect.bisect_right(sec_starts, bar) - 1)
    first_off = {}                   # section idx -> first syllable offset
    for off, bar in sorted((o, b) for (o, b) in beat_to_syl.values()):
        idx = section_index(bar)
        first_off.setdefault(idx, off)

    # snap each boundary to the nearest lyric line start, so sections split on
    # whole phrases (corrects small syllable-distribution drift / pickup notes)
    line_starts = [0] + [i + 1 for i, ch in enumerate(block) if ch == '\n']
    snap = lambda a: min(line_starts, key=lambda s: abs(s - a))
    bounds = sorted(((snap(a), idx) for idx, a in first_off.items()))
    for j, (a, idx) in enumerate(bounds):
        b = bounds[j + 1][0] if j + 1 < len(bounds) else len(block)
        text = block[a:b].rstrip()
        if not text.strip():
            continue
        line_chords = [{'pos': off - a, 'chord': nm}
                       for off, nm in placed if a <= off < a + len(text)]
        seen, cleaned = set(), []
        for c in sorted(line_chords, key=lambda x: x['pos']):
            key = (c['pos'], c['chord'])
            if key not in seen:
                seen.add(key)
                cleaned.append(c)
        sections[idx]['lyrics'] = {'text': text, 'chords': cleaned}

    sigs = sorted({mb.findtext('Time') or '4/4' for mb in master_bars})

    # ---- tempo (first Tempo automation; Value is "<bpm> <beat-unit>") ----
    tempo = None
    for auto in root.iter('Automation'):
        if _text(auto.find('Type')) == 'Tempo':
            try:
                tempo = int(float(_text(auto.find('Value')).split()[0]))
            except (ValueError, IndexError):
                pass
            break

    return {
        'metadata': {
            'title':  _text(root.find('./Score/Title')).strip('"'),
            'artist': _text(root.find('./Score/Artist')),
            'album':  _text(root.find('./Score/Album')),
            'tempo_bpm': tempo,
            'time_signatures': sigs,
            'bars': len(master_bars),
            'lyric_track': track_names[vocal_pos] if vocal_pos is not None else None,
            'chord_track': track_names[chord_pos] if chord_pos is not None else None,
        },
        'chords': chords,
        'sections': sections,
    }

# --------------------------------------------------------------------------- #
def main(argv):
    if not argv or argv[0] in ('-h', '--help'):
        print(__doc__)
        return 0
    src = argv[0]
    out_path = None
    if '-o' in argv:
        out_path = argv[argv.index('-o') + 1]
    xml = read_gpif(src)
    if '--gpif' in argv:                       # also dump the raw score.gpif
        open(os.path.splitext(src)[0] + '.gpif', 'wb').write(xml)
    data = parse_gpif(xml)
    if not data['metadata']['title']:          # fall back to the file name
        data['metadata']['title'] = os.path.splitext(os.path.basename(src))[0]
    if out_path is None:
        out_path = os.path.splitext(os.path.basename(src))[0] + '.json'
    json.dump(data, open(out_path, 'w'), indent=2, ensure_ascii=False)
    m = data['metadata']
    print(f"Wrote {out_path}")
    tempo = f", {m['tempo_bpm']} bpm" if m.get('tempo_bpm') else ''
    print(f"  {m['title']} — {m['artist']}  ({m['bars']} bars, {', '.join(m['time_signatures'])}{tempo})")
    print(f"  lyric track: {m['lyric_track']}   chord track: {m['chord_track']}")
    print(f"  chords: {', '.join(data['chords']) or '(none)'}")
    print(f"  sections: {' -> '.join(s['name'] for s in data['sections'])}")
    return 0

if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
