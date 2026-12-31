package service

import (
	"crypto/sha256"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func imageCountBillingApplies(key *APIKey, endpoint bool) bool {
	return endpoint && key != nil && key.Group != nil && key.Group.ImageCountBilling && key.Group.AllowImageGeneration &&
		(key.Group.Platform == PlatformOpenAI || key.Group.Platform == PlatformComposite)
}

const geminiObservedImageCountKey = "gemini_observed_image_count"
const geminiImageObservationKey = "gemini_image_observation"
const geminiImageObservationLimit = 1024

type geminiImageObservation struct {
	seen     map[[32]byte]struct{}
	overflow bool
	// SVG and raster previews only represent the same output within a candidate.
	candidates map[[32]byte]geminiCandidateImages
	total      int
}

type geminiCandidateImages struct{ svg, raster int }

// Only an embedded data URI can prove an inline/file mirror without
// contacting a remote file service. Same MIME alone is not evidence.
func geminiImageIdentity(mime, content string, file bool) (string, bool) {
	if !file {
		return content, true
	}
	if len(content) < 5 || !strings.EqualFold(content[:5], "data:") {
		return content, false
	}
	head, raw, ok := strings.Cut(content, ",")
	if ok && raw != "" && strings.EqualFold(head, "data:"+mime+";base64") {
		return raw, true
	}
	return content, false
}

// Retain only bounded fingerprints, never provider images. Occurrences within
// one candidate distinguish repeated images in a snapshot; repeated snapshots
// and distinct incremental chunks share the same deduplication set.
func observeGeminiImageCount(c *gin.Context, body []byte) {
	if c == nil || len(body) == 0 {
		return
	}
	stored, _ := c.Get(geminiImageObservationKey)
	state, _ := stored.(*geminiImageObservation)
	if state != nil && state.overflow {
		return
	}
	var observe func(gjson.Result)
	observe = func(value gjson.Result) {
		if value.IsArray() {
			value.ForEach(func(_, item gjson.Result) bool { observe(item); return state == nil || !state.overflow })
			return
		}
		if nested := value.Get("response"); nested.IsObject() {
			value = nested
		}
		for ci, candidate := range value.Get("candidates").Array() {
			candidateID := strconv.Itoa(ci)
			if index := candidate.Get("index"); index.Exists() {
				candidateID = index.String()
			}
			var occurrences [2]map[[32]byte]int
			for _, part := range candidate.Get("content.parts").Array() {
				if part.Get("thought").Bool() {
					continue
				}
				for _, key := range []string{"inlineData", "inline_data", "fileData", "file_data"} {
					data := part.Get(key)
					mime := data.Get("mimeType").String()
					if mime == "" {
						mime = data.Get("mime_type").String()
					}
					mime = geminiImageMediaType(mime)
					if !strings.HasPrefix(mime, "image/") || mime == "image/" {
						continue
					}
					value := data.Get("data")
					if key == "fileData" || key == "file_data" {
						value = data.Get("fileUri")
						if !value.Exists() {
							value = data.Get("file_uri")
						}
					}
					if value.Type != gjson.String || strings.TrimSpace(value.Str) == "" {
						continue
					}
					content := value.Str
					if state == nil {
						state = &geminiImageObservation{seen: make(map[[32]byte]struct{}), candidates: make(map[[32]byte]geminiCandidateImages)}
						c.Set(geminiImageObservationKey, state)
					}
					file := key == "fileData" || key == "file_data"
					payload, embedded := geminiImageIdentity(mime, content, file)
					identityKind := mime
					if !embedded {
						// Provider snapshots may correct the MIME of the same remote file.
						identityKind = "uri"
					}
					side := 0
					if file {
						side = 1
					}
					if occurrences[side] == nil {
						occurrences[side] = make(map[[32]byte]int)
					}
					digest := sha256.Sum256([]byte(candidateID + "\x00" + identityKind + "\x00" + payload))
					occurrences[side][digest]++
					identity := sha256.Sum256(append(digest[:], []byte(strconv.Itoa(occurrences[side][digest]))...))
					if _, exists := state.seen[identity]; !exists {
						if len(state.seen) >= geminiImageObservationLimit {
							state.overflow = true
							c.Set(geminiObservedImageCountKey, 0)
							return
						}
						state.seen[identity] = struct{}{}
						key := sha256.Sum256([]byte(candidateID))
						counts := state.candidates[key]
						before := max(counts.svg, counts.raster)
						if mime == "image/svg+xml" {
							counts.svg++
						} else {
							counts.raster++
						}
						state.total += max(counts.svg, counts.raster) - before
						state.candidates[key] = counts
					}
					break
				}
			}
		}
	}
	observe(gjson.ParseBytes(body))
	if state != nil && !state.overflow {
		c.Set(geminiObservedImageCountKey, state.total)
	}
}
