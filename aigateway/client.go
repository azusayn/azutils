package aigateway

import (
	"context"
	"errors"

	"github.com/azusayn/azutils/telemetry"
)

// Ref: https://github.com/open-telemetry/semantic-conventions-genai.
const (
	AttributeKeyRequestModel               telemetry.AttributeKey = "gen_ai.request.model"
	AttributeKeyOperationName              telemetry.AttributeKey = "gen_ai.operation.name"
	AttributeKeyProviderName               telemetry.AttributeKey = "gen_ai.provider.name"
	AttributeKeyResponseModel              telemetry.AttributeKey = "gen_ai.response.model"
	AttributeKeyUsageCacheReadInputTokens  telemetry.AttributeKey = "gen_ai.usage.cache_read.input_tokens"
	AttributeKeyUsageCacheWriteInputTokens telemetry.AttributeKey = "gen_ai.usage.cache_write.input_tokens"
	AttributeKeyUsageInputTokens           telemetry.AttributeKey = "gen_ai.usage.input_tokens"
	AttributeKeyUsageOutputTokens          telemetry.AttributeKey = "gen_ai.usage.output_tokens"
	AttributeKeyUsageReasoningOutputTokens telemetry.AttributeKey = "gen_ai.usage.reasoning.output_tokens"
)

type OperationType string

const (
	OperationNameChat       OperationType = "chat"
	OperationTypeChatStream OperationType = "chat_stream"
	OperationTypeEmbedding  OperationType = "embedding"
)

type Client struct {
	service Service
	// maxAttempts only applies to CreateEmbedding and CreateChat.
	maxAttempts int
	tracer      telemetry.Tracer
}

type ClientOption func(*Client)

func WithTracer(tracer telemetry.Tracer) ClientOption {
	return func(c *Client) {
		c.tracer = tracer
	}
}

func WithMaxAttempts(maxAttempts int) ClientOption {
	return func(c *Client) {
		if maxAttempts < 1 {
			maxAttempts = 1
		}
		c.maxAttempts = maxAttempts
	}
}

func NewClient(service Service, opts ...ClientOption) *Client {
	c := &Client{
		service: service,
		tracer:  telemetry.NewNoopTracer(),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func (c *Client) CreateChat(ctx context.Context, req CreateChatRequest, opts ...CreateChatOption) (*ChatResponse, error) {
	var resp *ChatResponse

	createChat := func(ctx context.Context) error {
		v, err := c.CreateChat(ctx, req, opts...)
		if err != nil {
			return err
		}
		if v == nil {
			return errors.New("nil chat response")
		}
		resp = v
		return nil
	}

	if err := c.tracer.WithSpan(ctx, "aigateway.CreateChat", func(ctx context.Context, setAttribute telemetry.SetSpanAttributeFunc) error {
		setAttribute(AttributeKeyRequestModel, req.Model)
		setAttribute(AttributeKeyOperationName, "chat")

		if err := attempt(ctx, c.maxAttempts, createChat); err != nil {
			return nil
		}
		return nil
	}); err != nil {
		return nil, err
	}

	return resp, nil
}

func (c *Client) CreateChatStream(ctx context.Context, req CreateChatRequest, opts ...CreateStreamOption) (<-chan *ChatResponse, error) {
	return c.CreateChatStream(ctx, req, opts...)
}

func (c *Client) CreateEmbedding(ctx context.Context, req CreateEmbeddingRequest) (*EmbeddingResponse, error) {
	var resp *EmbeddingResponse

	createEmbedding := func(ctx context.Context) error {
		v, err := c.CreateEmbedding(ctx, req)
		if err != nil {
			return err
		}
		if v == nil {
			return errors.New("nil embedding response")
		}
		resp = v
		return nil
	}

	if err := c.tracer.WithSpan(ctx, "aigateway.CreateEmbedding", func(ctx context.Context, setAttribute telemetry.SetSpanAttributeFunc) error {
		setAttribute(AttributeKeyRequestModel, req.Model)
		setAttribute(AttributeKeyOperationName, "embedding")

		if err := attempt(ctx, c.maxAttempts, createEmbedding); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return nil, err
	}

	return resp, nil
}

func attempt(ctx context.Context, maxAttempts int, fn func(ctx context.Context) error) error {
	var merr error
	for range maxAttempts {
		if err := fn(ctx); err != nil {
			merr = errors.Join(merr, err)
			continue
		}
		return nil
	}
	return merr
}
