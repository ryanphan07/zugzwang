package enginerun

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

// LambdaInvoker is the Invoker for the real function. The SDK's own retries
// are off: a throttle comes back to the dispatcher, which retries one
// invocation at a time (D64), and an invocation is never sent twice by the SDK.
type LambdaInvoker struct {
	client   *lambda.Client
	function string
}

// NewLambdaInvoker uses the environment's credentials (the workflow's role).
func NewLambdaInvoker(ctx context.Context, region, function string) (*LambdaInvoker, error) {
	var opts []func(*awsconfig.LoadOptions) error
	if region != "" {
		opts = append(opts, awsconfig.WithRegion(region))
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("load AWS config: %w", err)
	}
	client := lambda.NewFromConfig(cfg, func(o *lambda.Options) { o.RetryMaxAttempts = 1 })
	return &LambdaInvoker{client: client, function: function}, nil
}

// Invoke is a synchronous invocation with the log tail.
func (l *LambdaInvoker) Invoke(ctx context.Context, payload []byte) (InvokeResult, error) {
	out, err := l.client.Invoke(ctx, &lambda.InvokeInput{
		FunctionName:   aws.String(l.function),
		InvocationType: types.InvocationTypeRequestResponse,
		LogType:        types.LogTypeTail,
		Payload:        payload,
	})
	if err != nil {
		var tm *types.TooManyRequestsException
		if errors.As(err, &tm) {
			return InvokeResult{}, fmt.Errorf("%w: %v", ErrThrottled, err)
		}
		return InvokeResult{}, err
	}
	tail, err := base64.StdEncoding.DecodeString(aws.ToString(out.LogResult))
	if err != nil {
		return InvokeResult{}, fmt.Errorf("decode log tail: %w", err)
	}
	return InvokeResult{Payload: out.Payload, FunctionError: aws.ToString(out.FunctionError), LogTail: string(tail)}, nil
}

// UnreservedConcurrency reads the account's UnreservedConcurrentExecutions.
func (l *LambdaInvoker) UnreservedConcurrency(ctx context.Context) (int, error) {
	out, err := l.client.GetAccountSettings(ctx, &lambda.GetAccountSettingsInput{})
	if err != nil {
		return 0, err
	}
	if out.AccountLimit == nil || out.AccountLimit.UnreservedConcurrentExecutions == nil {
		return 0, errors.New("account settings carry no unreserved concurrency")
	}
	return int(*out.AccountLimit.UnreservedConcurrentExecutions), nil
}
