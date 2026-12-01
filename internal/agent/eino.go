package agent

import (
	"context"
	"errors"
	"io"
	"math"

	"github.com/cloudwego/eino/adk"
	einoModel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	v1 "github.com/wuyuetianjian/kratos-template-for-all/api/agent/v1"
	"github.com/wuyuetianjian/kratos-template-for-all/internal/modelcenter"
)

const basicAgentID = "temperate"

type gatewayModel struct {
	gateway modelcenter.Gateway
	run     Run
}

func (m gatewayModel) Generate(ctx context.Context, messages []*schema.Message, _ ...einoModel.Option) (*schema.Message, error) {
	ctx = modelcenter.WithExpectedVersion(ctx, m.run.ModelID, m.run.ModelVersion)
	output, err := m.gateway.Chat(ctx, m.run.ModelID, modelcenter.Internal, modelInput(messages))
	if err != nil {
		return nil, err
	}
	return chunkMessage(output.Message.Content, output.Usage), nil
}

func (m gatewayModel) Stream(ctx context.Context, messages []*schema.Message, _ ...einoModel.Option) (*schema.StreamReader[*schema.Message], error) {
	ctx = modelcenter.WithExpectedVersion(ctx, m.run.ModelID, m.run.ModelVersion)
	reader, writer := schema.Pipe[*schema.Message](1)
	go func() {
		defer writer.Close()
		defer func() {
			if recover() != nil {
				writer.Send(nil, v1.ErrorAuthorizationUnavailable("model stream failed"))
			}
		}()
		err := m.gateway.StreamChat(ctx, m.run.ModelID, modelcenter.Internal, modelInput(messages), func(delta modelcenter.ChatDelta) error {
			if len(delta.ToolCalls) != 0 {
				return v1.ErrorModelAccessDenied("tool calls are unavailable in basic chat")
			}
			if writer.Send(chunkMessage(delta.Content, delta.Usage), nil) {
				return context.Canceled
			}
			return nil
		})
		if err != nil {
			writer.Send(nil, err)
		}
	}()
	return reader, nil
}

func modelInput(messages []*schema.Message) modelcenter.ChatInput {
	input := modelcenter.ChatInput{Messages: make([]modelcenter.Message, 0, len(messages))}
	for _, item := range messages {
		input.Messages = append(input.Messages, modelcenter.Message{Role: string(item.Role), Content: item.Content})
	}
	return input
}

func chunkMessage(content string, usage *modelcenter.TokenUsage) *schema.Message {
	message := &schema.Message{Role: schema.Assistant, Content: content}
	if usage != nil && usage.Input <= math.MaxInt && usage.Output <= math.MaxInt && usage.Total <= math.MaxInt {
		message.ResponseMeta = &schema.ResponseMeta{Usage: &schema.TokenUsage{
			PromptTokens: int(usage.Input), CompletionTokens: int(usage.Output), TotalTokens: int(usage.Total),
		}}
	}
	return message
}

func runEino(ctx context.Context, models modelcenter.Gateway, run Run, history []Message, prompt string,
	emit func(string, *modelcenter.TokenUsage) error,
) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	assistant, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name: basicAgentID, Model: gatewayModel{gateway: models, run: run}, MaxIterations: 1,
	})
	if err != nil {
		return err
	}
	runner := adk.NewRunner(ctx, adk.RunnerConfig{Agent: assistant, EnableStreaming: true})
	input := make([]*schema.Message, 0, len(history)+1)
	for index := len(history) - 1; index >= 0; index-- {
		entry := history[index]
		input = append(input, &schema.Message{Role: schema.RoleType(entry.Role), Content: entry.Content})
	}
	input = append(input, schema.UserMessage(prompt))
	events := runner.Run(ctx, input)
	for {
		event, ok := events.Next()
		if !ok {
			return ctx.Err()
		}
		if event.Err != nil {
			return event.Err
		}
		if event.Output == nil || event.Output.MessageOutput == nil {
			continue
		}
		output := event.Output.MessageOutput
		if output.IsStreaming {
			if err := consumeStream(output.MessageStream, emit); err != nil {
				return err
			}
		} else if err := emitMessage(output.Message, emit); err != nil {
			return err
		}
	}
}

func consumeStream(reader *schema.StreamReader[*schema.Message], emit func(string, *modelcenter.TokenUsage) error) error {
	if reader == nil {
		return nil
	}
	defer reader.Close()
	for {
		message, err := reader.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := emitMessage(message, emit); err != nil {
			return err
		}
	}
}

func emitMessage(message *schema.Message, emit func(string, *modelcenter.TokenUsage) error) error {
	if message == nil || message.Role != schema.Assistant {
		return nil
	}
	var usage *modelcenter.TokenUsage
	if message.ResponseMeta != nil && message.ResponseMeta.Usage != nil {
		report := message.ResponseMeta.Usage
		usage = &modelcenter.TokenUsage{Input: int64(report.PromptTokens), Output: int64(report.CompletionTokens), Total: int64(report.TotalTokens)}
	}
	return emit(message.Content, usage)
}
