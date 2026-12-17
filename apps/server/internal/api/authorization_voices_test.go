package api

import (
	"bytes"
	"mime/multipart"
	"testing"

	"github.com/pocketbase/pocketbase/tools/filesystem"

	"github.com/KevinBonnoron/sirene/apps/server/internal/audio"
)

func testVoiceAccess(t *testing.T, h *authzFixture) {
	pb, api := records("voices"), "/api/voices"
	t.Run("create", func(t *testing.T) {
		h.each(t, func(t *testing.T, a actor) {
			h.check(t, a.jwt, "POST", pb, map[string]any{"user": a.id, "name": "Browser voice"}, 200)
			h.check(t, a.key, "POST", api, voiceForm(t, "name", "API voice", nil), 201)
		})
	})

	wav := audio.BuildWAV([]byte{0, 0}, 16000)
	for _, visibility := range []string{"private", "public"} {
		t.Run(visibility, func(t *testing.T) {
			public := visibility == "public"
			voice := h.seed(t, "voices", map[string]any{"user": h.owner.id, "name": visibility, "public": public})
			file, err := filesystem.NewFileFromBytes(wav, "sample.wav")
			if err != nil {
				t.Fatal(err)
			}
			sample := h.seed(t, "voice_samples", map[string]any{"voice": voice.Id, "audio": file})
			samples := api + "/" + voice.Id + "/samples"
			h.each(t, func(t *testing.T, a actor) {
				own := a == h.owner
				visible := own || public
				h.list(t, a.jwt, pb, voice.Id, visible)
				h.list(t, a.key, api, voice.Id, visible)
				// The admin dashboard expands a generation's voice, not its samples.
				h.view(t, a.jwt, pb, voice.Id, visible || a == h.admin)
				h.view(t, a.key, api, voice.Id, visible)

				h.list(t, a.jwt, records("voice_samples"), sample.Id, visible)
				h.view(t, a.jwt, records("voice_samples"), sample.Id, visible)
				if visible {
					h.list(t, a.key, samples, sample.Id, true)
				} else {
					h.check(t, a.key, "GET", samples, nil, 404)
				}

				update, pbAdd, apiAdd := 404, 400, 404
				if own {
					update, pbAdd, apiAdd = 200, 200, 201
				}
				h.check(t, a.jwt, "PATCH", pb+"/"+voice.Id, map[string]any{"name": "Edited " + visibility}, update)
				h.check(t, a.key, "PUT", api+"/"+voice.Id, voiceForm(t, "name", "Renamed "+visibility, nil), update)
				h.check(t, a.jwt, "POST", records("voice_samples"), voiceForm(t, "voice", voice.Id, wav), pbAdd)
				h.check(t, a.key, "POST", samples, voiceForm(t, "transcript", "Hello", wav), apiAdd)
			})
		})
	}
}

func voiceForm(t *testing.T, field, value string, wav []byte) formBody {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField(field, value); err != nil {
		t.Fatal(err)
	}
	if wav != nil {
		part, err := writer.CreateFormFile("audio", "sample.wav")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(wav); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return formBody{contentType: writer.FormDataContentType(), data: body.Bytes()}
}
