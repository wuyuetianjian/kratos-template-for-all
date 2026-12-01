package knowledge

import (
	"hash/fnv"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const maxChunks = 4096
const vectorBatch = 16

func splitDocument(body []byte, p Profile) ([]ChunkSpan, error) {
	if !utf8.Valid(body) || strings.ContainsRune(string(body), 0) {
		return nil, invalid()
	}
	var offsets []int
	for offset := range string(body) {
		offsets = append(offsets, offset)
	}
	offsets = append(offsets, len(body))
	var chunks []ChunkSpan
	for start := 0; start < len(offsets)-1; {
		end := min(start+p.ChunkChars, len(offsets)-1)
		if end < len(offsets)-1 {
			segment := string(body[offsets[start+p.ChunkChars/2]:offsets[end]])
			if boundary := strings.LastIndex(segment, "\n\n"); boundary != -1 {
				byteEnd := offsets[start+p.ChunkChars/2] + boundary + 2
				if next, found := slices.BinarySearch(offsets, byteEnd); found {
					end = next
				}
			}
		}
		span := ChunkSpan{Start: offsets[start], End: offsets[end]}
		if strings.TrimSpace(string(body[span.Start:span.End])) != "" {
			span.Digest = DigestBody(body[span.Start:span.End])
			chunks = append(chunks, span)
		}
		if len(chunks) > maxChunks {
			return nil, invalid()
		}
		if end == len(offsets)-1 {
			break
		}
		start = end - p.OverlapChars
	}
	if len(chunks) == 0 {
		return nil, invalid()
	}
	return chunks, nil
}

func lexical(text string) SparseVector {
	tokens := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	weights := make(map[uint32]float64)
	add := func(term string) {
		h := fnv.New32a()
		_, _ = h.Write([]byte(term))
		weights[h.Sum32()]++
	}
	for _, token := range tokens {
		if strings.ContainsFunc(token, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			for _, r := range token {
				add(string(r))
			}
			continue
		}
		add(token)
	}
	var out SparseVector
	for index := range weights {
		out.Indices = append(out.Indices, index)
	}
	slices.Sort(out.Indices)
	var norm float64
	for _, index := range out.Indices {
		weight := 1 + math.Log(weights[index])
		out.Values = append(out.Values, weight)
		norm += weight * weight
	}
	for i := range out.Values {
		out.Values[i] /= math.Sqrt(norm)
	}
	if len(out.Indices) == 0 {
		out.Indices, out.Values = []uint32{}, []float64{}
	}
	return out
}

func validDense(vector []float64, dimension int) bool {
	if len(vector) != dimension {
		return false
	}
	var norm float64
	for _, value := range vector {
		norm += value * value
	}
	return norm > 0 && !math.IsInf(norm, 0) && !math.IsNaN(norm)
}

func PointIDs(ref Ref, p Publication) []string {
	ids := make([]string, 0, len(p.Spans))
	for ordinal := range p.Spans {
		digest := Digest([]any{ResourceKey(ref), p.IndexName, p.RevisionID, p.Generation, p.ContentVersion, p.ACLVersion, p.ResourceEpoch, ordinal})
		ids = append(ids, uuid.NewSHA1(uuid.NameSpaceOID, []byte(digest)).String())
	}
	return ids
}
