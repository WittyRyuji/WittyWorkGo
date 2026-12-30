package desktop

import (
	"crypto/rand"
	"encoding/json"
	"fmt"

	"wittycode/core"
	"wittycode/desktop/service"
)

// dataPartEvent carries a fragment only across the native desktop boundary.
// dataPartEvent 只在原生桌面桥上传输分片。
const dataPartEvent = "witty:data-part"

// inlineBudget leaves room below the native 8192 byte out-of-line threshold.
// inlineBudget 为原生 8192 字节引用阈值预留余量。
const inlineBudget = 6 << 10

// dataPart is self-identifying. Bytes are decoded as UTF-8 only after ordered reassembly.
// dataPart 自带分组身份，按序合并后才解码 UTF-8。
type dataPart struct {
	SID      core.SessionID    `json:"sid"`
	Group    string            `json:"group"`
	Delivery *service.Delivery `json:"delivery,omitempty"`
	Index    int               `json:"partIndex"`
	Count    int               `json:"partCount"`
	Total    int               `json:"totalBytes"`
	Data     []byte            `json:"data"`
}

// splitEvent sends bounded slices without allocating a second full encoded message.
// splitEvent 按最终封装长度发送有界切片，不额外保存整条编码副本。
func splitEvent(payload any, measure func(dataPart) int, send func(dataPart)) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if len(raw) > 16<<20 {
		return fmt.Errorf("desktop event exceeds reassembly limit")
	}
	p := dataPart{Group: rand.Text(), Total: len(raw)}
	switch v := payload.(type) {
	case service.DeliveredEvent:
		p.SID = v.SessionID
		p.Delivery = &v.Delivery
	case core.DataWitty:
		p.SID = v.SessionID
	default:
		return fmt.Errorf("unexpected desktop event type %T", payload)
	}
	for size := 3840; size >= 240; size /= 2 {
		p.Count = (len(raw) + size - 1) / size
		p.Index = p.Count - 1
		p.Data = raw[:min(size, len(raw))]
		if measure(p) > inlineBudget {
			continue
		}
		for i := 0; i < p.Count; i++ {
			p.Index = i
			p.Data = raw[i*size : min((i+1)*size, len(raw))]
			send(p)
		}
		return nil
	}
	return fmt.Errorf("desktop stream header exceeds %d bytes", inlineBudget)
}
