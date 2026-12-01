package connector

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

const WebhookBodyLimit = 16 << 10

func (m *Manager) Receive(ctx context.Context, id, timestamp, signature string, body []byte) error {
	item := m.registry.items[id]
	now := time.Now()
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	window := m.registry.limits.webhookWindow
	if item == nil || err != nil || timestamp != strconv.FormatInt(seconds, 10) ||
		seconds < now.Unix()-int64(window/time.Second) || seconds > now.Unix()+int64(window/time.Second) ||
		len(body) == 0 || len(body) > WebhookBodyLimit {
		return denied()
	}
	digest, err := hex.DecodeString(strings.TrimPrefix(signature, "sha256="))
	if err != nil || len(signature) != len("sha256=")+sha256.Size*2 || !strings.HasPrefix(signature, "sha256=") {
		return denied()
	}
	mac := hmac.New(sha256.New, []byte(item.cfg.GetWebhookSecret()))
	_, _ = mac.Write([]byte("tpc-v1\n" + id + "\n" + timestamp + "\n"))
	_, _ = mac.Write(body)
	if !hmac.Equal(digest, mac.Sum(nil)) {
		return denied()
	}
	event, err := decodeWebhook(body)
	if err != nil {
		return err
	}
	if err := m.repo.Ensure(ctx, id, item.scopeKey, now); err != nil {
		return err
	}
	receipt := hash([]byte(id + "\x00" + event.EventID))
	return m.repo.Receive(ctx, id, item.scopeKey, receipt, now, now.Add(window*2))
}
