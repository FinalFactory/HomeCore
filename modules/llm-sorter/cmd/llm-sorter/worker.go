package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/llm-sorter/internal/llm"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/nats-io/nats.go"
)

// Upgrade existing durable consumers in place to preserve their delivery cursor.
func (s *service) subscribe() (*nats.Subscription, error) {
	const maxDeliver = 10
	info, err := s.js.ConsumerInfo(sdk.StreamName, "llm-sorter")
	if err != nil && !errors.Is(err, nats.ErrConsumerNotFound) {
		return nil, err
	}
	if info != nil && info.Config.MaxDeliver != maxDeliver {
		cfg := info.Config
		cfg.MaxDeliver = maxDeliver
		if _, err = s.js.UpdateConsumer(sdk.StreamName, &cfg); err != nil {
			return nil, err
		}
	}
	return s.js.PullSubscribe(sdk.SubjectMailReceived, "llm-sorter", nats.BindStream(sdk.StreamName), nats.AckExplicit(), nats.AckWait(3*time.Minute), nats.MaxDeliver(maxDeliver))
}

func (s *service) consume(ctx context.Context) {
	for ctx.Err() == nil {
		sub, err := s.subscribe()
		if err == nil {
			s.ready.Store(true)
			for ctx.Err() == nil {
				msgs, fetchErr := sub.Fetch(1, nats.MaxWait(5*time.Second))
				if errors.Is(fetchErr, nats.ErrTimeout) {
					continue
				}
				if fetchErr != nil {
					err = fetchErr
					break
				}
				for _, msg := range msgs {
					if err := s.process(ctx, msg.Data); err != nil {
						if errors.Is(err, llm.ErrSchema) {
							_ = msg.Term()
							continue
						}
						s.retries.Add(1)
						delay := 5 * time.Second
						if meta, e := msg.Metadata(); e == nil {
							delay <<= min(meta.NumDelivered-1, 6)
						}
						log.Printf("retrying classification in %s: %v", delay, err)
						_ = msg.NakWithDelay(delay)
					} else {
						_ = msg.Ack()
						s.processed.Add(1)
					}
				}
			}
		}
		s.ready.Store(false)
		if ctx.Err() == nil {
			log.Printf("waiting for mail stream: %v", err)
			time.Sleep(3 * time.Second)
		}
	}
}

var mailClient = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (s *service) process(ctx context.Context, data []byte) error {
	var env sdk.Envelope
	var mail sdk.MailReceivedEvent
	if json.Unmarshal(data, &env) != nil || env.Type != sdk.SubjectMailReceived || env.Source != "core.mail" || json.Unmarshal(env.Payload, &mail) != nil || uuid.Validate(mail.MessageID) != nil {
		return llm.ErrSchema
	}
	if mail.Backfill {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(s.mail, "/")+"/messages/"+mail.MessageID, nil)
	if err != nil {
		return err
	}
	token, err := s.mailToken(ctx)
	if err != nil {
		return err
	}
	req.Header.Set(sdk.HeaderModuleToken, token)
	resp, err := mailClient.Do(req)
	if err != nil {
		return errors.New("mail module unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return nil
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("mail HTTP %d", resp.StatusCode)
	}
	var detail struct {
		Plain string `json:"body_plain"`
		HTML  string `json:"body_html"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&detail); err != nil {
		return errors.New("invalid mail response")
	}
	if detail.Plain == "" && detail.HTML == "" {
		detail.Plain = mail.Snippet
	}
	client := s.client()
	start := time.Now()
	result, err := client.Classify(ctx, llm.Mail{Subject: mail.Subject, Body: detail.Plain, HTML: detail.HTML})
	latency := time.Since(start)
	if err != nil {
		return err
	}
	for _, event := range result.Events(mail.MessageID) {
		if enrichment, ok := event.Payload.(sdk.MailEnrichedEvent); ok {
			enrichment.Provider = client.Config.Provider
			enrichment.Model = client.Config.Model
			enrichment.AccountID = mail.AccountID
			event.Payload = enrichment
		}
		id := uuid.NewSHA1(uuid.NameSpaceURL, []byte(event.Subject+"/"+mail.MessageID)).String()
		raw, err := sdk.NewEnvelope(id, event.Subject, "core.llm-sorter", event.Payload)
		if err != nil {
			return err
		}
		if _, err = s.js.Publish(event.Subject, raw, nats.MsgId(id), nats.Context(ctx)); err != nil {
			return err
		}
	}
	item := classification{MessageID: mail.MessageID, Subject: mail.Subject, Category: result.Category, Labels: result.Labels, Summary: result.Summary, Suspicious: result.Suspicious, Provider: client.Config.Provider, Model: client.Config.Model, LatencyMS: latency.Milliseconds(), CreatedAt: time.Now().UTC()}
	// A history failure must not replay published enrichments or approvals.
	if err := s.recordClassification(ctx, item); err != nil {
		log.Print("Could not save classification history")
	}
	return nil
}

func (s *service) mailToken(ctx context.Context) (string, error) {
	if s.secret == "" {
		return "", errors.New("missing internal secret")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.core, "/")+"/api/internal/service-token", strings.NewReader(`{"module_id":"core.llm-sorter","audience":"core.mail"}`))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.secret)
	resp, err := mailClient.Do(req)
	if err != nil {
		return "", errors.New("Core unavailable")
	}
	defer resp.Body.Close()
	var reply struct {
		Token string `json:"token"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&reply) != nil || reply.Token == "" {
		return "", fmt.Errorf("service token unavailable (HTTP %d)", resp.StatusCode)
	}
	return reply.Token, nil
}
