// Package tunnel speaks the AWS IoT Secure Tunneling V2 WebSocket protocol
// (subprotocol aws.iot.securetunneling-2.0, single service) for the box's break-glass shell
// (docs/contract.md §12). It is shared by the agent (destination) and the operator tool cmd/breakglass
// (source). Reference: aws-iot-securetunneling-localproxy, docs/V2WebSocketProtocolGuide.md and
// resources/Message.proto.
package tunnel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// MessageType is Message.Type of the V2 schema.
type MessageType int32

const (
	TypeUnknown      MessageType = 0
	TypeData         MessageType = 1
	TypeStreamStart  MessageType = 2
	TypeStreamReset  MessageType = 3
	TypeSessionReset MessageType = 4
	TypeServiceIDs   MessageType = 5
)

// MaxPayloadBytes is the protocol's per-message payload limit (63 KiB).
const MaxPayloadBytes = 63 * 1024

// Message is the V2 protobuf message:
//
//	message Message {
//	  Type type = 1; int32 streamId = 2; bool ignorable = 3; bytes payload = 4;
//	  string serviceId = 5; repeated string availableServiceIds = 6;
//	}
//
// Field 7 (connectionId, V3 only) is never sent; when received it is skipped like any unknown field.
type Message struct {
	Type                MessageType
	StreamID            int32
	Ignorable           bool
	Payload             []byte
	ServiceID           string
	AvailableServiceIDs []string
}

const (
	wireVarint  = 0
	wireFixed64 = 1
	wireBytes   = 2
	wireFixed32 = 5
)

// ponytail: a hand-written codec for six scalar fields instead of the protobuf runtime; proto3
// omits default values, which is what the service expects.

// Marshal encodes the message without the 2-byte length prefix.
func (message Message) Marshal() []byte {
	var encoded []byte
	appendVarint := func(field int, value uint64) {
		encoded = binary.AppendUvarint(encoded, uint64(field)<<3|wireVarint)
		encoded = binary.AppendUvarint(encoded, value)
	}
	appendBytes := func(field int, value []byte) {
		encoded = binary.AppendUvarint(encoded, uint64(field)<<3|wireBytes)
		encoded = binary.AppendUvarint(encoded, uint64(len(value)))
		encoded = append(encoded, value...)
	}
	if message.Type != 0 {
		// int32 and enums are sign-extended to 64 bits on the wire.
		appendVarint(1, uint64(int64(message.Type)))
	}
	if message.StreamID != 0 {
		appendVarint(2, uint64(int64(message.StreamID)))
	}
	if message.Ignorable {
		appendVarint(3, 1)
	}
	if len(message.Payload) > 0 {
		appendBytes(4, message.Payload)
	}
	if message.ServiceID != "" {
		appendBytes(5, []byte(message.ServiceID))
	}
	for _, serviceID := range message.AvailableServiceIDs {
		appendBytes(6, []byte(serviceID))
	}
	return encoded
}

// Unmarshal decodes one message (without its length prefix), skipping unknown fields.
func Unmarshal(encoded []byte) (Message, error) {
	var message Message
	for len(encoded) > 0 {
		key, size := binary.Uvarint(encoded)
		if size <= 0 {
			return message, errors.New("malformed field key")
		}
		encoded = encoded[size:]
		field, wireType := key>>3, key&7
		switch wireType {
		case wireVarint:
			value, size := binary.Uvarint(encoded)
			if size <= 0 {
				return message, fmt.Errorf("malformed varint in field %d", field)
			}
			encoded = encoded[size:]
			switch field {
			case 1:
				message.Type = MessageType(int32(value))
			case 2:
				message.StreamID = int32(value)
			case 3:
				message.Ignorable = value != 0
			}
		case wireBytes:
			length, size := binary.Uvarint(encoded)
			if size <= 0 || length > math.MaxInt32 || uint64(len(encoded)-size) < length {
				return message, fmt.Errorf("malformed length in field %d", field)
			}
			value := encoded[size : size+int(length)]
			encoded = encoded[size+int(length):]
			switch field {
			case 4:
				message.Payload = append([]byte(nil), value...)
			case 5:
				message.ServiceID = string(value)
			case 6:
				message.AvailableServiceIDs = append(message.AvailableServiceIDs, string(value))
			}
		case wireFixed64:
			if len(encoded) < 8 {
				return message, fmt.Errorf("truncated field %d", field)
			}
			encoded = encoded[8:]
		case wireFixed32:
			if len(encoded) < 4 {
				return message, fmt.Errorf("truncated field %d", field)
			}
			encoded = encoded[4:]
		default:
			return message, fmt.Errorf("unsupported wire type %d in field %d", wireType, field)
		}
	}
	return message, nil
}
