package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"

	"resilient/internal/store"
)

const (
	GlobalChatTopic      = "/resilient/chat/global"
	DirectChatProtocolID = "/resilient/dm/1.0.0"
	dmStreamTimeout      = 15 * time.Second
)

type ChatRoom struct {
	ctx     context.Context
	h       host.Host
	topic   *pubsub.Topic
	sub     *pubsub.Subscription
	s       *store.Store
	pubMu   sync.RWMutex
	publish func(string, interface{})
}

func setupChatRoom(ctx context.Context, h host.Host, ps *pubsub.PubSub, s *store.Store) (*ChatRoom, error) {
	topic, err := ps.Join(GlobalChatTopic)
	if err != nil {
		return nil, err
	}

	sub, err := topic.Subscribe()
	if err != nil {
		return nil, err
	}

	cr := &ChatRoom{
		ctx:   ctx,
		h:     h,
		topic: topic,
		sub:   sub,
		s:     s,
	}

	h.SetStreamHandler(DirectChatProtocolID, cr.handleDirectMessageStream)

	go cr.readLoop()
	return cr, nil
}

// SetEventPublisher wires an SSE/event broadcaster for realtime chat delivery.
func (cr *ChatRoom) SetEventPublisher(fn func(string, interface{})) {
	cr.pubMu.Lock()
	cr.publish = fn
	cr.pubMu.Unlock()
}

func (cr *ChatRoom) emit(eventType string, payload interface{}) {
	cr.pubMu.RLock()
	fn := cr.publish
	cr.pubMu.RUnlock()
	if fn != nil {
		fn(eventType, payload)
	}
}

func (cr *ChatRoom) handleDirectMessageStream(s network.Stream) {
	defer s.Close()
	_ = s.SetDeadline(time.Now().Add(dmStreamTimeout))

	var sm store.SocialMessage
	if err := json.NewDecoder(s).Decode(&sm); err != nil {
		log.Printf("Failed to decode direct message stream: %v", err)
		return
	}

	// Cryptographically pin author to the authenticated libp2p remote peer ID
	sm.AuthorID = s.Conn().RemotePeer().String()
	sm.RecipientID = cr.h.ID().String()
	if sm.ID == "" {
		sm.ID = uuid.New().String()
	}
	if sm.CreatedAt == 0 {
		sm.CreatedAt = time.Now().Unix()
	}

	if err := cr.s.InsertSocialMessage(&sm); err != nil {
		log.Printf("Failed to save direct message: %v", err)
		return
	}
	cr.emit("chat_message", &sm)
}

func (cr *ChatRoom) readLoop() {
	for {
		msg, err := cr.sub.Next(cr.ctx)
		if err != nil {
			log.Printf("Chat readLoop exited: %v", err)
			return
		}

		// Don't process our own messages, we already saved them
		if msg.ReceivedFrom == cr.h.ID() {
			continue
		}

		var sm store.SocialMessage
		if err := json.Unmarshal(msg.Data, &sm); err != nil {
			log.Printf("Failed to unmarshal chat msg: %v", err)
			continue
		}

		// Save to db
		if err := cr.s.InsertSocialMessage(&sm); err != nil {
			log.Printf("Failed to save chat msg to db: %v", err)
			continue
		}
		cr.emit("chat_message", &sm)
	}
}

func (cr *ChatRoom) Publish(content string, refTargetID string) (*store.SocialMessage, error) {
	sm := &store.SocialMessage{
		ID:          uuid.New().String(),
		Topic:       GlobalChatTopic,
		AuthorID:    cr.h.ID().String(),
		Content:     content,
		RefTargetID: refTargetID,
		CreatedAt:   time.Now().Unix(),
	}

	data, err := json.Marshal(sm)
	if err != nil {
		return nil, err
	}

	// Publish to network
	if err := cr.topic.Publish(cr.ctx, data); err != nil {
		return nil, err
	}

	// Save locally too
	if err := cr.s.InsertSocialMessage(sm); err != nil {
		log.Printf("Failed to save own message to db: %v", err)
	}
	cr.emit("chat_message", sm)

	return sm, nil
}

func (cr *ChatRoom) PublishDirect(content string, recipientID string) (*store.SocialMessage, error) {
	targetPeer, err := peer.Decode(recipientID)
	if err != nil {
		return nil, fmt.Errorf("invalid peer ID: %w", err)
	}

	sm := &store.SocialMessage{
		ID:          uuid.New().String(),
		Topic:       "direct",
		AuthorID:    cr.h.ID().String(),
		RecipientID: recipientID,
		Content:     content,
		CreatedAt:   time.Now().Unix(),
	}

	data, err := json.Marshal(sm)
	if err != nil {
		return nil, err
	}

	reqCtx, cancel := context.WithTimeout(cr.ctx, dmStreamTimeout)
	defer cancel()

	s, err := cr.h.NewStream(reqCtx, targetPeer, DirectChatProtocolID)
	if err != nil {
		return nil, fmt.Errorf("failed to dial peer for DM %s: %w", recipientID, err)
	}
	defer s.Close()
	_ = s.SetDeadline(time.Now().Add(dmStreamTimeout))

	if _, err := s.Write(data); err != nil {
		return nil, fmt.Errorf("failed to stream DM to peer %s: %w", recipientID, err)
	}

	if err := cr.s.InsertSocialMessage(sm); err != nil {
		log.Printf("Failed to save own DM to db: %v", err)
	}
	cr.emit("chat_message", sm)

	return sm, nil
}
