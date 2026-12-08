package workbench

import (
	"compress/flate"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Lee-xeo/Claude-Cage/internal/cage"
)

// The guest bridge blocks in pactl subscribe until something is playing, then
// runs parec. linuxTemplate rewrites the monitor name with the guest profile.
const audioOutputCommand = "exec /usr/bin/python3 -I - --device=null.monitor"

const (
	audioFrameDemand byte = 1
	audioFramePCM    byte = 2
	// One 20 ms stereo packet. A playing stream still sends each of these,
	// including digital silence, so quiet gaps keep their place in the timeline.
	audioFrameMax = 48000 * 2 * 2 / 50
)

var audioFormat = struct {
	Format     string `json:"format"`
	SampleRate int    `json:"sample_rate"`
	Channels   int    `json:"channels"`
}{"s16le", 48000, 2}

// Audio is a local output stream. It does not grant guest Internet access and
// cannot select a microphone, arbitrary guest command, or host audio source.
func (s *Server) audio(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	available := !s.closing && !s.guestUpdateRequired
	s.mu.Unlock()
	if !available || !s.vmRunning() {
		http.Error(w, "请先启动并更新 Cage 环境", http.StatusConflict)
		return
	}
	if !websocket.IsWebSocketUpgrade(r) {
		jsonReply(w, audioFormat)
		return
	}
	s.mu.Lock()
	if s.audioClients >= 4 {
		s.mu.Unlock()
		http.Error(w, "声音连接过多，请关闭重复的工作台窗口", http.StatusConflict)
		return
	}
	s.audioClients++
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.audioClients--; s.mu.Unlock() }()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	command, renderErr := s.linuxTemplate(audioOutputCommand)
	if renderErr != nil {
		http.Error(w, "音频创建配置无效", http.StatusConflict)
		return
	}
	cmd := s.sshCommand(ctx, "-T", s.sshTarget(), "--", command)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		http.Error(w, "声音连接未能建立", http.StatusBadGateway)
		return
	}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		http.Error(w, "声音连接未能建立", http.StatusBadGateway)
		return
	}
	if err = cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = pipe.Close()
		http.Error(w, "声音连接未能建立", http.StatusBadGateway)
		return
	}
	defer func() { cancel(); _ = stdin.Close(); _ = pipe.Close(); _ = cmd.Wait() }()
	// python3 reads the program from stdin until EOF, then runs it. The
	// bridge writes nothing until that program is running.
	if _, err = io.WriteString(stdin, cage.GuestAudioOutputScript()); err != nil {
		http.Error(w, "声音连接未能建立", http.StatusBadGateway)
		return
	}
	if err = stdin.Close(); err != nil {
		http.Error(w, "声音连接未能建立", http.StatusBadGateway)
		return
	}
	s.streamAudio(w, r.WithContext(ctx), pipe)
}

func (s *Server) streamAudio(w http.ResponseWriter, r *http.Request, source io.ReadCloser) {
	defer source.Close()
	ws, err := s.upgradeWithCompression(w, r, true)
	if err != nil {
		return
	}
	defer ws.Close()
	ws.SetReadLimit(1024)
	if err := ws.SetCompressionLevel(flate.BestSpeed); err != nil {
		return
	}
	ws.EnableWriteCompression(false)
	_ = ws.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if ws.WriteJSON(audioFormat) != nil {
		return
	}
	// Reading is necessary to observe the client disconnect. The client sends
	// no audio or commands; any data message closes this output-only stream.
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer ws.Close()
		_ = sendAudioPCM(ws, source)
	}()
	defer func() { _ = source.Close(); _ = ws.Close(); <-done }()
	// The stream is output-only. Do not read/decompress incoming data: a wire
	// read limit alone does not bound the expanded size of a compressed message.
	_, _, _ = ws.NextReader()
}

func writeAudioFrame(w io.Writer, kind byte, payload []byte) error {
	if (kind != audioFrameDemand && kind != audioFramePCM) || len(payload) > 0xFFFFFF {
		return errors.New("invalid audio frame")
	}
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(kind)<<24|uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func readAudioFrame(r io.Reader) (byte, []byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	word := binary.BigEndian.Uint32(hdr[:])
	kind := byte(word >> 24)
	n := int(word & 0xFFFFFF)
	if kind != audioFrameDemand && kind != audioFramePCM {
		return 0, nil, errors.New("invalid audio frame")
	}
	if kind == audioFrameDemand && n > 64 || kind == audioFramePCM && n > audioFrameMax {
		return 0, nil, errors.New("invalid audio frame")
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return kind, payload, nil
}

func sendAudioPCM(ws *websocket.Conn, source io.Reader) error {
	for {
		kind, payload, err := readAudioFrame(source)
		if err != nil {
			return err
		}
		switch kind {
		case audioFrameDemand:
			var demand struct {
				Demand bool `json:"demand"`
			}
			if json.Unmarshal(payload, &demand) != nil || !json.Valid(payload) {
				return errors.New("invalid audio demand")
			}
			_ = ws.SetWriteDeadline(time.Now().Add(2 * time.Second))
			if writeErr := ws.WriteJSON(demand); writeErr != nil {
				return writeErr
			}
		case audioFramePCM:
			payload = payload[:len(payload)-len(payload)%4]
			if len(payload) == 0 {
				continue
			}
			// Preserve every packet of a playing stream, including quiet gaps
			// and very soft sounds. Dropping those changes the player's timeline.
			// Only exact zeroes are compressed. Idle guests send no packets:
			// parec is not running, so this loop blocks in readAudioFrame.
			ws.EnableWriteCompression(audioPCMSilent(payload))
			_ = ws.SetWriteDeadline(time.Now().Add(2 * time.Second))
			if writeErr := ws.WriteMessage(websocket.BinaryMessage, payload); writeErr != nil {
				return writeErr
			}
		}
	}
}

func audioPCMSilent(packet []byte) bool {
	for _, b := range packet {
		if b != 0 {
			return false
		}
	}
	return true
}
