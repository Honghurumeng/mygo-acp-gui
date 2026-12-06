package agybridge

// textChunkRunes is how much text one synthesized frame carries. The CLI
// appends every frame to the message at once, so the value only decides how
// often the answer is repainted; 48 runes keeps long answers readable without
// flooding the ACP connection.
const textChunkRunes = 48

// streamBase copies the fields every frame of one answer repeats.
func streamBase(response map[string]any) map[string]any {
	base := make(map[string]any, 3)
	for _, name := range []string{"modelVersion", "responseId"} {
		if value, ok := response[name]; ok {
			base[name] = value
		}
	}
	return base
}

// streamFrames splits a complete Gemini response into the frames a stream would
// have carried: text in chunks, media and function calls each in one frame, and
// a last frame with the finish reason and the usage.
func streamFrames(response map[string]any, base map[string]any) []map[string]any {
	candidates, _ := response["candidates"].([]any)
	frames := make([]map[string]any, 0, 16)
	var finishReason any
	for index, raw := range candidates {
		candidate, _ := raw.(map[string]any)
		if value, ok := candidate["finishReason"]; ok && finishReason == nil {
			finishReason = value
		}
		content, _ := candidate["content"].(map[string]any)
		parts, _ := content["parts"].([]any)
		role, _ := content["role"].(string)
		if role == "" {
			role = "model"
		}
		for _, rawPart := range parts {
			part, _ := rawPart.(map[string]any)
			if text, ok := part["text"].(string); ok && onlyText(part) {
				for _, chunk := range chunkRunes(text, textChunkRunes) {
					frames = append(frames, frameWith(base, index, role, []any{map[string]any{"text": chunk}}))
				}
				continue
			}
			frames = append(frames, frameWith(base, index, role, []any{part}))
		}
		if len(parts) == 0 && role != "" {
			// A candidate with no parts still needs its role somewhere, so a
			// CLI that only reads the role from the first frame sees it.
			frames = append(frames, frameWith(base, index, role, nil))
		}
	}
	last := make(map[string]any, len(base)+2)
	for name, value := range base {
		last[name] = value
	}
	lastCandidate := map[string]any{"index": 0}
	if finishReason != nil {
		lastCandidate["finishReason"] = finishReason
	} else {
		lastCandidate["finishReason"] = "STOP"
	}
	last["candidates"] = []any{lastCandidate}
	if usage, ok := response["usageMetadata"]; ok {
		last["usageMetadata"] = usage
	}
	return append(frames, last)
}

// frameWith builds one candidate frame.
func frameWith(base map[string]any, index int, role string, parts []any) map[string]any {
	frame := make(map[string]any, len(base)+1)
	for name, value := range base {
		frame[name] = value
	}
	candidate := map[string]any{"index": index}
	if parts != nil {
		candidate["content"] = map[string]any{"role": role, "parts": parts}
	} else {
		candidate["content"] = map[string]any{"role": role}
	}
	frame["candidates"] = []any{candidate}
	return frame
}

// onlyText reports whether a part is a plain text part, so a thought or a
// signed part keeps its own frame.
func onlyText(part map[string]any) bool {
	for name := range part {
		if name != "text" {
			return false
		}
	}
	return true
}

// chunkRunes splits text on rune boundaries, so a frame never carries half a
// character.
func chunkRunes(text string, size int) []string {
	if size <= 0 {
		return []string{text}
	}
	runes := []rune(text)
	if len(runes) == 0 {
		return nil
	}
	chunks := make([]string, 0, (len(runes)/size)+1)
	for start := 0; start < len(runes); start += size {
		end := start + size
		if end > len(runes) {
			end = len(runes)
		}
		chunks = append(chunks, string(runes[start:end]))
	}
	return chunks
}
