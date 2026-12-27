package sessions

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/zirachw/tether/internal/harnesses"
	"github.com/zirachw/tether/internal/paths"
	"github.com/zirachw/tether/internal/state"
)

type ChatCopy struct {
	OriginDriver string `json:"origin_driver"`
	OriginID     string `json:"origin_id"`
	TargetDriver string `json:"target_driver"`
	CopyID       string `json:"copy_id"`
	// What was written, and what the target app reads back from it
	WrittenCount int    `json:"written_count"`
	WrittenMark  string `json:"written_mark"`
	CopyMark     string `json:"copy_mark"`
	// The original when the copy was written, and its name in the note of the first message
	WrittenFolder   string `json:"written_folder,omitempty"`
	WrittenTitle    string `json:"written_title,omitempty"`
	NoteTitle       string `json:"note_title,omitempty"`
	WrittenArchived bool   `json:"written_archived,omitempty"`
}

type copiesDoc struct {
	Copies []ChatCopy `json:"copies"`
}

type copyLookupKey struct {
	driver string
	id     string
}

const copiesFile = "share-sync.json"

func MarkTexts(pairs [][2]string) string {
	encoded, _ := json.Marshal(pairs)
	sum := sha256.Sum256(encoded)

	return hex.EncodeToString(sum[:])
}

func MarkSession(session harnesses.NormalizedSession) string {
	pairs := make([][2]string, len(session.Messages))
	for i, msg := range session.Messages {
		pairs[i] = [2]string{msg.Role, msg.Text}
	}

	return MarkTexts(pairs)
}

func LoadCopies(p paths.Paths) []ChatCopy {
	raw, err := os.ReadFile(filepath.Join(p.StateDir, copiesFile))
	if err != nil {
		return nil
	}

	var doc copiesDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}

	return doc.Copies
}

func SaveCopies(p paths.Paths, copies []ChatCopy) error {
	if copies == nil {
		copies = []ChatCopy{}
	}

	return state.WriteJSONFile(filepath.Join(p.StateDir, copiesFile), copiesDoc{Copies: copies})
}

func LinkCopies(
	p paths.Paths,
	sessions []harnesses.NormalizedSession,
) []harnesses.NormalizedSession {
	byCopy := map[copyLookupKey]ChatCopy{}
	for _, item := range LoadCopies(p) {
		byCopy[copyLookupKey{driver: item.TargetDriver, id: item.CopyID}] = item
	}

	kept := make([]harnesses.NormalizedSession, 0, len(sessions))

	for _, session := range sessions {
		copyRec, found := matchCopyRecord(session, byCopy)
		if !found {
			kept = append(kept, session)

			continue
		}

		// A copy that nobody continued only repeats its original
		if MarkSession(session) == copyRec.CopyMark {
			continue
		}

		session.ForkedFromDriver = copyRec.OriginDriver
		session.ForkedFromNativeID = copyRec.OriginID
		kept = append(kept, session)
	}

	return kept
}

func matchCopyRecord(
	session harnesses.NormalizedSession,
	byCopy map[copyLookupKey]ChatCopy,
) (ChatCopy, bool) {
	allIDs := append([]string{session.NativeID}, session.PriorNativeIDs...)
	for _, cid := range allIDs {
		if rec, ok := byCopy[copyLookupKey{driver: session.Driver, id: cid}]; ok {
			return rec, true
		}
	}

	return ChatCopy{}, false
}
