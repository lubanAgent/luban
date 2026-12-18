package main

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// 同一段固定回复，不接真实网关，不据此比较模型质量或性能。
type demoModel struct{}

var _ model.BaseChatModel = demoModel{}

func (demoModel) Generate(context.Context, []*schema.Message, ...model.Option) (*schema.Message, error) {
	return schema.AssistantMessage("客户询问订单送达时间，客服将于明天下午确认配送时间并电话回复。", nil), nil
}

func (demoModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, fmt.Errorf("demo model does not support streaming")
}
