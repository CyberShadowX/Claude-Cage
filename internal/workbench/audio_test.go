package workbench

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Lee-xeo/Claude-Cage/internal/guestprofile"
)

func TestAudioBoundary(t *testing.T) {
	s := testServer(t)
	if w := request(s, "GET", "/api/audio", "", "", false); w.Code != 401 {
		t.Fatal("audio allowed without session", w.Code)
	}
	s.account.lock()
	if w := request(s, "GET", "/api/audio", "", "", true); w.Code != 423 {
		t.Fatal("audio allowed while locked", w.Code)
	}
	r := httptest.NewRequest("GET", s.origin+"/api/audio", nil)
	r.Header.Set("Upgrade", "websocket")
	r.Header.Set("Origin", "https://other.example")
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("cross-origin audio allowed", w.Code)
	}
}

func TestAudioStreamsWholeFramesAndClosesOnCancellation(t *testing.T) {
	s := testServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	finished := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(finished)
		s.streamAudio(w, r.WithContext(ctx), reader, true)
	}))
	defer server.Close()
	s.origin = server.URL
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), http.Header{"Origin": {server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_, header, err := ws.ReadMessage()
	var format map[string]any
	if err != nil || json.Unmarshal(header, &format) != nil || format["sample_rate"] != float64(48000) {
		t.Fatal("missing audio format", err)
	}
	packet := bytes.Repeat([]byte{0, 128, 255, 127}, 960)
	framed := new(bytes.Buffer)
	if err := writeAudioFrame(framed, audioFramePCM, packet); err != nil {
		t.Fatal(err)
	}
	raw := framed.Bytes()
	go func() { _, _ = writer.Write(raw[:13]); _, _ = writer.Write(raw[13:]) }()
	kind, data, err := ws.ReadMessage()
	if err != nil || kind != websocket.BinaryMessage || !bytes.Equal(data, packet) {
		t.Fatal("PCM frame changed", err)
	}
	cancel()
	_ = ws.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err = ws.ReadMessage(); err == nil {
		t.Fatal("cancelled stream stayed open")
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("audio handler leaked")
	}
}

func TestAudioIdleDemandDoesNotForwardPCM(t *testing.T) {
	s := testServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	finished := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(finished)
		s.streamAudio(w, r.WithContext(ctx), reader, true)
	}))
	defer server.Close()
	s.origin = server.URL
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), http.Header{"Origin": {server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if _, _, err = ws.ReadMessage(); err != nil {
		t.Fatal("missing audio format", err)
	}
	type audioMsg struct {
		kind int
		data []byte
		err  error
	}
	incoming := make(chan audioMsg, 4)
	go func() {
		for {
			kind, data, err := ws.ReadMessage()
			incoming <- audioMsg{kind, append([]byte(nil), data...), err}
			if err != nil {
				return
			}
		}
	}()
	read := func() audioMsg {
		t.Helper()
		select {
		case msg := <-incoming:
			return msg
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for an audio message")
			return audioMsg{}
		}
	}
	if err = writeAudioFrame(writer, audioFrameDemand, []byte(`{"demand":false}`)); err != nil {
		t.Fatal(err)
	}
	msg := read()
	var demand struct {
		Demand bool `json:"demand"`
	}
	if msg.err != nil || msg.kind != websocket.TextMessage || json.Unmarshal(msg.data, &demand) != nil || demand.Demand {
		t.Fatalf("idle demand was not forwarded: kind=%d data=%q err=%v", msg.kind, msg.data, msg.err)
	}
	// The guest bridge is blocked in read, not pacing 20 ms packets.
	select {
	case msg = <-incoming:
		t.Fatalf("idle audio produced a packet: kind=%d bytes=%d err=%v", msg.kind, len(msg.data), msg.err)
	case <-time.After(150 * time.Millisecond):
	}
	packet := bytes.Repeat([]byte{1, 2, 3, 4}, 8)
	if err = writeAudioFrame(writer, audioFrameDemand, []byte(`{"demand":true}`)); err != nil {
		t.Fatal(err)
	}
	if err = writeAudioFrame(writer, audioFramePCM, packet); err != nil {
		t.Fatal(err)
	}
	msg = read()
	if msg.err != nil || msg.kind != websocket.TextMessage || json.Unmarshal(msg.data, &demand) != nil || !demand.Demand {
		t.Fatalf("playback demand was not forwarded: kind=%d data=%q err=%v", msg.kind, msg.data, msg.err)
	}
	msg = read()
	if msg.err != nil || msg.kind != websocket.BinaryMessage || !bytes.Equal(msg.data, packet) {
		t.Fatal("playing stream did not forward PCM", msg.err)
	}
	cancel()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("audio handler leaked")
	}
}

func TestAudioDemandQuerySelectsTheIdleBridge(t *testing.T) {
	with := httptest.NewRequest(http.MethodGet, "/api/audio?connection=abc&demand=1", nil)
	without := httptest.NewRequest(http.MethodGet, "/api/audio?connection=abc", nil)
	if !audioClientWantsDemand(with) || audioClientWantsDemand(without) {
		t.Fatalf("demand query with=%v without=%v", audioClientWantsDemand(with), audioClientWantsDemand(without))
	}
}

func TestAudioLegacyStreamStaysContinuous(t *testing.T) {
	s := testServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	finished := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(finished)
		s.streamAudio(w, r.WithContext(ctx), reader, false)
	}))
	defer server.Close()
	s.origin = server.URL
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), http.Header{"Origin": {server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	kind, data, err := ws.ReadMessage()
	want := []byte("{\"format\":\"s16le\",\"sample_rate\":48000,\"channels\":2}\n")
	if err != nil || kind != websocket.TextMessage || !bytes.Equal(data, want) {
		t.Fatalf("legacy hello changed: kind=%d data=%q err=%v", kind, data, err)
	}
	packet := bytes.Repeat([]byte{9, 8, 7, 6}, audioFrameMax/4)
	go func() { _, _ = writer.Write(packet) }()
	kind, data, err = ws.ReadMessage()
	if err != nil || kind != websocket.BinaryMessage || !bytes.Equal(data, packet) {
		t.Fatalf("legacy stream did not stay continuous PCM: kind=%d bytes=%d err=%v", kind, len(data), err)
	}
	cancel()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("audio handler leaked")
	}
}

func TestAudioOutputMonitorFollowsProfile(t *testing.T) {
	profile, err := guestprofile.New(guestprofile.Options{AudioName: "speakers"})
	if err != nil {
		t.Fatal(err)
	}
	if got := profile.Linux(audioOutputCommand); got != "exec /usr/bin/python3 -I - --device=speakers.monitor" {
		t.Fatal(got)
	}
}
