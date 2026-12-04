package aigateway

import (
	"context"
	"errors"
	"strconv"

	"github.com/azusayn/azutils/telemetry"
)

// Ref: https://github.com/open-telemetry/semantic-conventions-genai.
const (
	AttributeKeyOperationName              telemetry.AttributeKey = "gen_ai.operation.name"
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
			return
		}
		c.maxAttempts = maxAttempts
	}
}

func NewClient(service Service, opts ...ClientOption) *Client {
	c := &Client{
		service:     service,
		tracer:      telemetry.NewNoopTracer(),
		maxAttempts: 1,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func (c *Client) CreateChat(ctx context.Context, req CreateChatRequest, opts ...CreateChatOption) (*ChatResponse, error) {
	var resp *ChatResponse

	createChat := func(ctx context.Context) error {
		v, err := c.service.CreateChat(ctx, req, opts...)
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
		setAttribute(AttributeKeyOperationName, string(OperationNameChat))

		if err := attempt(ctx, c.maxAttempts, createChat); err != nil {
			return err
		}

		setAttribute(AttributeKeyResponseModel, resp.Model)
		setUsageAttributes(setAttribute, resp.Usage)

		return nil
	}); err != nil {
		return nil, err
	}

	return resp, nil
}

func (c *Client) CreateChatStream(ctx context.Context, req CreateChatRequest, onResponse func(*ChatResponse) error, opts ...CreateStreamOption) error {
	stream, err := c.service.CreateChatStream(ctx, req, opts...)
	if err != nil {
		return err
	}

	var (
		responseModel string
		usage         CompletionUsage
	)

	createChatStream := func(ctx context.Context, setAttribute telemetry.SetSpanAttributeFunc) error {
		setAttribute(AttributeKeyOperationName, string(OperationTypeChatStream))
		defer func() {
			setAttribute(AttributeKeyResponseModel, responseModel)
			setUsageAttributes(setAttribute, &usage)
		}()

		for {
			select {
			case resp, ok := <-stream:
				if !ok {
					return nil
				}

				responseModel = resp.Model
				if resp.Usage != nil {
					usage.PromptTokens += resp.Usage.PromptTokens
					usage.CompletionTokens += resp.Usage.CompletionTokens
					usage.PromptTokensDetails.CachedTokens += resp.Usage.PromptTokensDetails.CachedTokens
					usage.PromptTokensDetails.CacheWriteTokens += resp.Usage.PromptTokensDetails.CacheWriteTokens
					usage.CompletionTokensDetails.ReasoningTokens += resp.Usage.CompletionTokensDetails.ReasoningTokens
				}

				if err := onResponse(resp); err != nil {
					return err
				}

			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}

	return c.tracer.WithSpan(ctx, "aigateway.CreateChatStream", createChatStream)
}

func (c *Client) CreateEmbedding(ctx context.Context, req CreateEmbeddingRequest) (*EmbeddingResponse, error) {
	var resp *EmbeddingResponse

	createEmbedding := func(ctx context.Context) error {
		v, err := c.service.CreateEmbedding(ctx, req)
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
		setAttribute(AttributeKeyOperationName, string(OperationTypeEmbedding))

		if err := attempt(ctx, c.maxAttempts, createEmbedding); err != nil {
			return err
		}

		setAttribute(AttributeKeyResponseModel, resp.Model)
		setUsageAttributes(setAttribute, resp.Usage)

		return nil
	}); err != nil {
		return nil, err
	}

	return resp, nil
}

func setUsageAttributes(setAttribute telemetry.SetSpanAttributeFunc, usage *CompletionUsage) {
	if usage == nil {
		usage = &CompletionUsage{}
	}
	setAttribute(AttributeKeyUsageCacheReadInputTokens, strconv.FormatInt(usage.PromptTokensDetails.CachedTokens, 10))
	setAttribute(AttributeKeyUsageCacheWriteInputTokens, strconv.FormatInt(usage.PromptTokensDetails.CacheWriteTokens, 10))
	setAttribute(AttributeKeyUsageInputTokens, strconv.FormatInt(usage.PromptTokens, 10))
	setAttribute(AttributeKeyUsageOutputTokens, strconv.FormatInt(usage.CompletionTokens, 10))
	setAttribute(AttributeKeyUsageReasoningOutputTokens, strconv.FormatInt(usage.CompletionTokensDetails.ReasoningTokens, 10))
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
