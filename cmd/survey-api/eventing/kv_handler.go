// Copyright The Linux Foundation and each contributor to LFX.
// SPDX-License-Identifier: MIT

package eventing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/linuxfoundation/lfx-v2-survey-service/internal/domain"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/vmihailenco/msgpack/v5"
)

const (
	V1ObjectsBucket = "v1-objects"

	// tombstoneMarker is written to a mapping key after successful deletion,
	// preventing duplicate delete events if the same KV delete is redelivered.
	tombstoneMarker = "!del"
)

// maxParentWait bounds how long a response waits for its parent survey after the
// parent is first confirmed missing. Unbounded waits would let permanently
// orphaned responses fill MaxAckPending and stall the consumer.
const maxParentWait = 10 * time.Minute

// isTombstonedMapping reports whether a mapping value is a tombstone marker.
func isTombstonedMapping(value []byte) bool {
	return string(value) == tombstoneMarker
}

// clearTombstone marks a restored resource as processed before its restore is
// published, so a newer delete is not mistaken for a completed one if the
// post-publish state write is rejected by the source fence.
func clearTombstone(ctx context.Context, kv domain.EventState, key string, logger *slog.Logger) (retry bool) {
	if _, err := kv.Put(ctx, key, []byte("1")); err != nil {
		if errors.Is(err, domain.ErrSourceSuperseded) {
			return false
		}
		logger.With(errKey, err, "key", key).WarnContext(ctx, "failed to clear tombstone before restore; retrying")
		return true
	}
	return false
}

// kvEntry implements a mock jetstream.KeyValueEntry interface for the handler
type kvEntry struct {
	key       string
	value     []byte
	operation jetstream.KeyValueOp
	revision  uint64
}

func (e *kvEntry) Key() string {
	return e.key
}

func (e *kvEntry) Value() []byte {
	return e.value
}

func (e *kvEntry) Operation() jetstream.KeyValueOp {
	return e.operation
}

func (e *kvEntry) Bucket() string {
	return V1ObjectsBucket
}

func (e *kvEntry) Created() time.Time {
	return time.Now()
}

func (e *kvEntry) Delta() uint64 {
	return 0
}

func (e *kvEntry) Revision() uint64 {
	return e.revision
}

// kvMessageHandler processes KV update messages from the consumer
func kvMessageHandler(
	ctx context.Context,
	msg jetstream.Msg,
	publisher domain.EventPublisher,
	idMapper domain.IDMapper,
	mappingsKV domain.EventState,
	v1ObjectsKV jetstream.KeyValue,
	inviteHandler *SurveyResponseInviteHandler,
	logger *slog.Logger,
) {
	// Parse the message as a KV entry
	headers := msg.Headers()
	subject := msg.Subject()

	// Extract key from the subject ($KV.{bucket}.{key})
	key := ""
	if len(subject) > len(fmt.Sprintf("$KV.%s.", V1ObjectsBucket)) {
		key = subject[len(fmt.Sprintf("$KV.%s.", V1ObjectsBucket)):]
	}

	// Determine operation from headers
	operation := jetstream.KeyValuePut // Default to PUT
	if opHeader := headers.Get("KV-Operation"); opHeader != "" {
		switch opHeader {
		case "DEL":
			operation = jetstream.KeyValueDelete
		case "PURGE":
			operation = jetstream.KeyValuePurge
		}
	}

	// Create a mock KV entry for the handler
	metadata, metadataErr := msg.Metadata()
	if metadataErr != nil || metadata == nil {
		metadata = &jetstream.MsgMetadata{NumDelivered: 1}
	}
	entry := &kvEntry{
		key:       key,
		value:     msg.Data(),
		operation: operation,
		revision:  metadata.Sequence.Stream,
	}

	// Process the KV entry and check if retry is needed
	shouldRetry := kvHandler(ctx, entry, publisher, idMapper, mappingsKV, v1ObjectsKV, inviteHandler, logger)
	if err := domain.CheckSourceFence(ctx); errors.Is(err, domain.ErrSourceSuperseded) {
		shouldRetry = false
	}

	// Handle message acknowledgment based on retry decision
	if shouldRetry {
		// Get message metadata to determine retry attempt number
		if metadataErr != nil {
			logger.With("error", metadataErr, "key", key).Warn("failed to get message metadata, using default delay")
		}

		// Calculate exponential backoff delay based on delivery attempt
		// Attempts: 1st retry = 2s, 2nd retry = 10s, 3rd+ retry = 20s
		var delay time.Duration
		switch metadata.NumDelivered {
		case 1:
			delay = 2 * time.Second
		case 2:
			delay = 10 * time.Second
		default:
			delay = 20 * time.Second
		}

		// NAK the message with exponential backoff delay
		// This allows time for parent objects (e.g., surveys) to be stored before retrying child objects (e.g., survey responses)
		if err := msg.NakWithDelay(delay); err != nil {
			logger.With("error", err, "key", key).Error("failed to NAK KV JetStream message for retry")
		} else {
			logger.With("key", key, "attempt", metadata.NumDelivered, "delay_seconds", delay.Seconds()).Warn("NAKed KV message for recoverable retry with capped backoff")
		}
	} else {
		// Acknowledge the message
		if err := msg.Ack(); err != nil {
			logger.With("error", err, "key", key).Error("failed to acknowledge KV JetStream message")
		}
	}
}

// kvHandler routes KV entries by operation type
// Returns true if the message should be retried (NAK), false if it should be acknowledged (ACK)
func kvHandler(
	ctx context.Context,
	entry jetstream.KeyValueEntry,
	publisher domain.EventPublisher,
	idMapper domain.IDMapper,
	mappingsKV domain.EventState,
	v1ObjectsKV jetstream.KeyValue,
	inviteHandler *SurveyResponseInviteHandler,
	logger *slog.Logger,
) bool {
	switch entry.Operation() {
	case jetstream.KeyValuePut:
		return handleKVPut(ctx, entry, publisher, idMapper, mappingsKV, v1ObjectsKV, inviteHandler, logger)
	case jetstream.KeyValueDelete, jetstream.KeyValuePurge:
		return handleKVDelete(ctx, entry, publisher, mappingsKV, logger)
	default:
		logger.With("key", entry.Key(), "operation", entry.Operation()).Debug("ignoring unknown KV operation")
		return false // ACK unknown operations
	}
}

// decodeKVValue decodes a KV entry value from JSON or msgpack into a map.
// Tries JSON first; on failure resets the map and retries with msgpack.
// Returns an error only if both formats fail.
func decodeKVValue(value []byte) (map[string]any, error) {
	var data map[string]any
	if err := json.Unmarshal(value, &data); err != nil {
		data = make(map[string]any)
		if msgErr := msgpack.Unmarshal(value, &data); msgErr != nil {
			return nil, fmt.Errorf("json: %w; msgpack: %w", err, msgErr)
		}
	}
	return data, nil
}

// handleKVPut processes PUT operations by routing to specific handlers based on key prefix
func handleKVPut(
	ctx context.Context,
	entry jetstream.KeyValueEntry,
	publisher domain.EventPublisher,
	idMapper domain.IDMapper,
	mappingsKV domain.EventState,
	v1ObjectsKV jetstream.KeyValue,
	inviteHandler *SurveyResponseInviteHandler,
	logger *slog.Logger,
) bool {
	key := entry.Key()

	// Parse the data (try JSON first, then msgpack)
	v1Data, err := decodeKVValue(entry.Value())
	if err != nil {
		logger.With(errKey, err, "key", key).ErrorContext(ctx, "failed to unmarshal KV entry data as JSON or msgpack")
		return false
	}

	// Check if this is a soft delete (record has _sdc_deleted_at field).
	if deletedAt, exists := v1Data["_sdc_deleted_at"]; exists && deletedAt != nil && deletedAt != "" {
		logger.With("key", key, "_sdc_deleted_at", deletedAt).InfoContext(ctx, "processing soft delete from KV bucket")
		return handleKVSoftDelete(ctx, entry, publisher, mappingsKV, logger)
	}

	// Extract the prefix (everything before the first period) for faster lookup.
	prefix := key
	if dotIndex := strings.Index(key, "."); dotIndex != -1 {
		prefix = key[:dotIndex]
	}

	// Route to specific handlers based on prefix
	switch prefix {
	case "itx-surveys":
		return handleSurveyUpdate(ctx, key, v1Data, publisher, idMapper, mappingsKV, logger)
	case "itx-survey-responses":
		return handleSurveyResponseUpdate(ctx, key, v1Data, publisher, idMapper, mappingsKV, v1ObjectsKV, inviteHandler, logger)
	case "surveymonkey-surveys":
		return handleSurveyTemplateUpdate(ctx, key, v1Data, publisher, mappingsKV, logger)
	default:
		// Not a survey-related key, ACK and skip
		logger.With("key", key, "prefix", prefix).Debug("skipping update - unsupported type")
		return false
	}
}

// handleKVDelete processes DELETE and PURGE operations
func handleKVDelete(
	ctx context.Context,
	entry jetstream.KeyValueEntry,
	publisher domain.EventPublisher,
	mappingsKV domain.EventState,
	logger *slog.Logger,
) bool {
	key := entry.Key()
	logger.With("key", key, "operation", entry.Operation()).InfoContext(ctx, "processing hard delete from KV bucket")
	return handleResourceDelete(ctx, entry, publisher, mappingsKV, logger)
}

// handleKVSoftDelete processes a soft delete (record with _sdc_deleted_at field).
// Returns true if the operation should be retried, false otherwise.
func handleKVSoftDelete(ctx context.Context,
	entry jetstream.KeyValueEntry,
	publisher domain.EventPublisher,
	mappingsKV domain.EventState,
	logger *slog.Logger,
) bool {
	return handleResourceDelete(ctx, entry, publisher, mappingsKV, logger)
}

// handleResourceDelete handles deletion of resources by key prefix.
// Returns true if the operation should be retried, false otherwise.
func handleResourceDelete(ctx context.Context,
	entry jetstream.KeyValueEntry,
	publisher domain.EventPublisher,
	mappingsKV domain.EventState,
	logger *slog.Logger) bool {
	// Extract the prefix (everything before the first period) for faster lookup.
	key := entry.Key()
	prefix := key
	if dotIndex := strings.Index(key, "."); dotIndex != -1 {
		prefix = key[:dotIndex]
	}

	// Extract UID from key (everything after the first period).
	uid := ""
	if dotIndex := strings.Index(key, "."); dotIndex != -1 && dotIndex < len(key)-1 {
		uid = key[dotIndex+1:]
	}

	if uid == "" {
		logger.With("key", key).WarnContext(ctx, "cannot extract UID from key for deletion")
		return false
	}

	// Route to appropriate delete handler based on prefix
	switch prefix {
	case "itx-surveys":
		return handleSurveyDelete(ctx, uid, publisher, mappingsKV, logger)
	case "itx-survey-responses":
		return handleSurveyResponseDelete(ctx, uid, publisher, mappingsKV, logger)
	case "surveymonkey-surveys":
		return handleSurveyTemplateDelete(ctx, uid, publisher, mappingsKV, logger)
	default:
		return false // ACK unsupported types
	}
}
