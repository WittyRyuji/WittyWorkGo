package capsule

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
	"wittycode/core"
	"wittycode/core/provider"
)

// Frame boundaries are persisted independently from public event numbers.
// Frame 边界独立于公共事件号持久化。
const (
	TurnBegin RecordKind = "turn_begin"
	StepBegin RecordKind = "step_begin"
	StepChunk RecordKind = "step_chunk"
	StepEnd   RecordKind = "step_end"
	TurnEnd   RecordKind = "turn_end"
)

// Frame addresses immutable chunks by record sequence, never by mutable byte offsets.
// Frame 按不可变序号引用分块，不依赖裁剪后可能变化的物理位置。
type Frame struct {
	Complete     bool                `json:"complete,omitempty"`
	Tools        []provider.ToolDecl `json:"tools,omitempty"`
	Instructions string              `json:"instructions,omitempty"`
	PartSizes    []int               `json:"partSizes,omitempty"`
	Version      int                 `json:"version"`
	Kind         RecordKind          `json:"kind"`
	TurnID       core.TurnID         `json:"turnId"`
	Epoch        uint64              `json:"epoch"`
	Step         uint32              `json:"step"`
	Block        uint64              `json:"block,omitempty"`
	Codec        string              `json:"codec,omitempty"`
	Size         int                 `json:"size,omitempty"`
	Digest       [32]byte            `json:"digest"`
	Data         []byte              `json:"data,omitempty"`
	References   []uint64            `json:"references,omitempty"`
	Model        string              `json:"model,omitempty"`
	Effort       provider.Effort     `json:"effort,omitempty"`
	ClientID     string              `json:"clientId,omitempty"`
}

// rowQuery works inside the rebuilding transaction without requesting a second connection.
// rowQuery 允许在重建事务内解析引用，无需第二条连接。
type rowQuery interface{ QueryRow(string, ...any) *sql.Row }

// EncodeBlock bounds the decompressed size and keeps compression only when worthwhile.
// EncodeBlock 限制解压大小，仅在节省足够空间时保留压缩数据。
func (f *Frame) EncodeBlock(raw []byte) error {
	if len(raw) == 0 || len(raw) > 4<<20 {
		return ErrRecordTooLarge
	}
	f.Kind = StepChunk
	f.Size = len(raw)
	f.Digest = sha256.Sum256(raw)
	f.Codec = "raw"
	f.Data = raw
	if len(raw) < 4096 {
		return nil
	}
	var b bytes.Buffer
	w, e := flate.NewWriter(&b, flate.BestSpeed)
	if e != nil {
		return e
	}
	if _, e = w.Write(raw); e != nil {
		return e
	}
	if e = w.Close(); e != nil {
		return e
	}
	if b.Len()*8+32 <= len(raw)*7 {
		f.Codec = "deflate"
		f.Data = b.Bytes()
	}
	return nil
}

// decodeBlock refuses oversized output, unknown codecs or a mismatched checksum.
// decodeBlock 拒绝解压超限、未知编码或摘要不一致。
func (f Frame) decodeBlock() ([]byte, error) {
	if f.Version != 2 || f.Size <= 0 || f.Size > 4<<20 {
		return nil, ErrShardCorrupt
	}
	data := f.Data
	switch f.Codec {
	case "raw":
	case "deflate":
		r := flate.NewReader(bytes.NewReader(data))
		defer r.Close()
		var err error
		data, err = io.ReadAll(io.LimitReader(r, int64(f.Size+1)))
		if err != nil {
			return nil, ErrShardCorrupt
		}
	default:
		return nil, ErrShardCorrupt
	}
	if len(data) != f.Size || sha256.Sum256(data) != f.Digest {
		return nil, ErrShardCorrupt
	}
	return data, nil
}

// reference rejects forward, foreign or malformed history edges, including during index reconstruction.
// reference 在重建索引时也拒绝前向、跨会话和损坏的引用。
func (c *Capsule) reference(q rowQuery, owner Record, seq uint64) (Record, error) {
	var ptr ShardPointer
	if seq == 0 || seq >= owner.Seq {
		return Record{}, ErrShardCorrupt
	}
	err := q.QueryRow("SELECT shard_no,byte_offset,byte_len FROM records WHERE sid=? AND seq=?", owner.SessionID, seq).Scan(&ptr.ShardNo, &ptr.ByteOffset, &ptr.ByteLen)
	if err != nil {
		return Record{}, ErrShardCorrupt
	}
	r, e := c.rawRecord(ptr)
	if e != nil {
		return Record{}, e
	}
	if r.Seq != seq || r.SessionID != owner.SessionID || r.TurnSeq != owner.TurnSeq || r.Frame == nil || r.Frame.Version != 2 || r.Frame.TurnID != owner.Frame.TurnID || r.Frame.Epoch > owner.Frame.Epoch {
		return Record{}, ErrShardCorrupt
	}
	return r, nil
}

// streamProjection consumes the raw prefix directly into final message strings.
// streamProjection 逐块组装最终消息字符串，不另存整段原始前缀。
type streamProjection struct {
	sizes   []int
	values  []string
	index   int
	current strings.Builder
}

// consume returns the metadata suffix after the final span, even across a UTF-8 byte split.
// consume 逐字节处理跨块字符，所有正文区间结束后仅返回元数据尾部。
func (p *streamProjection) consume(raw []byte) ([]byte, error) {
	for p.index < len(p.sizes) {
		size := p.sizes[p.index]
		if size < 0 {
			return nil, ErrShardCorrupt
		}
		if size == 0 {
			p.index++
			continue
		}
		if len(raw) == 0 {
			break
		}
		if p.current.Len() == 0 {
			// Never allocate an unbounded amount from an untrusted length field.
			// 不允许来自磁盘的不可信长度触发无界预分配。
			p.current.Grow(min(size, 16<<20))
		}
		n := min(size-p.current.Len(), len(raw))
		p.current.Write(raw[:n])
		raw = raw[n:]
		if p.current.Len() == size {
			p.values[p.index] = p.current.String()
			p.current.Reset()
			p.index++
		}
	}
	return raw, nil
}

// apply attaches verified spans without overwriting tools or opaque reasoning signatures.
// apply 将已验证区间归位，保留工具和思考签名。
func (p *streamProjection) apply(parts []provider.Part) error {
	if len(p.sizes) == 0 {
		return nil
	}
	if p.index != len(p.sizes) || len(p.sizes) != len(parts) {
		return ErrShardCorrupt
	}
	for i, l := range p.sizes {
		if l == 0 {
			continue
		}
		part := &parts[i]
		switch {
		case part.Kind == provider.PartText:
			part.Text = p.values[i]
		case part.Kind == provider.PartReasoning && part.Reasoning != nil:
			part.Reasoning.Text = p.values[i]
		default:
			return ErrShardCorrupt
		}
	}
	return nil
}

// projectStep reads acknowledged chunks in order, optionally borrowing the unconfirmed tail on interruption.
// projectStep 按序读取已确认块，仅在中断恢复时借用未确认的尾部。
func (c *Capsule) projectStep(r Record, q rowQuery, live map[uint64][]byte) (*streamProjection, []byte, error) {
	f := r.Frame
	if f == nil || len(f.References) == 0 {
		return nil, nil, ErrShardCorrupt
	}
	p := &streamProjection{sizes: f.PartSizes, values: make([]string, len(f.PartSizes))}
	var meta bytes.Buffer
	for i, id := range f.References {
		seq := uint64(i + 1)
		raw, ok := live[seq]
		if ok {
			if id != 0 {
				return nil, nil, ErrShardCorrupt
			}
		} else {
			part, err := c.reference(q, r, id)
			if err != nil {
				return nil, nil, err
			}
			b := part.Frame
			if b.Kind != StepChunk || b.Block != seq || b.Step != f.Step {
				return nil, nil, ErrShardCorrupt
			}
			raw, err = b.decodeBlock()
			if err != nil {
				return nil, nil, err
			}
		}
		tail, err := p.consume(raw)
		if err != nil {
			return nil, nil, err
		}
		if len(tail) > 0 {
			meta.Write(tail)
		}
	}
	return p, meta.Bytes(), nil
}

// InterruptedParts projects an incomplete stream without recording a successful step.
// InterruptedParts 仅为中断快照恢复正文，不生成步骤完成标志。
func (c *Capsule) InterruptedParts(turn uint32, f Frame, live map[uint64][]byte, parts []provider.Part) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	r := Record{Seq: ^uint64(0), SessionID: c.cfg.SessionID, TurnSeq: turn, Frame: &f}
	p, _, err := c.projectStep(r, c.idx.db, live)
	if err != nil {
		return err
	}
	return p.apply(parts)
}

// stepMessages restores message data once, preserving the original version-two encoding.
// stepMessages 一次还原消息，保持原有第二版分块编码不变。
func (c *Capsule) stepMessages(r Record, q rowQuery) ([]provider.Message, error) {
	p, meta, err := c.projectStep(r, q, nil)
	if err != nil {
		return nil, err
	}
	var msgs []provider.Message
	if json.Unmarshal(meta, &msgs) != nil || len(msgs) == 0 {
		return nil, ErrShardCorrupt
	}
	if err = p.apply(msgs[0].Parts); err != nil {
		return nil, err
	}
	return msgs, nil
}

// expand rehydrates a logical turn for legacy readers without ever duplicating its body on disk.
// expand 为历史读取者组装逻辑回合，磁盘上仅保留一份正文。
func (c *Capsule) expand(r *Record, q rowQuery) error {
	if r.Frame == nil {
		return nil
	}
	if r.Frame.Version != 2 {
		return ErrShardCorrupt
	}
	if r.Frame.Kind != TurnEnd {
		return nil
	}
	if r.Turn == nil || len(r.Frame.References) == 0 {
		return ErrShardCorrupt
	}
	r.Turn.Messages = nil
	for i, id := range r.Frame.References {
		step, err := c.reference(q, *r, id)
		if err != nil {
			return err
		}
		if step.Frame.Step != uint32(i) || i == 0 && step.Kind != TurnBegin || i > 0 && step.Kind != StepEnd {
			return ErrShardCorrupt
		}
		msgs, e := c.stepMessages(step, q)
		if e != nil {
			return e
		}
		r.Turn.Messages = append(r.Turn.Messages, msgs...)
	}
	return nil
}

// AppendFrame appends a private recovery record. It cannot publish a completed turn.
// AppendFrame 追加本机恢复记录，不发布已完成回合。
func (c *Capsule) AppendFrame(ctx context.Context, turn uint32, f Frame) (uint64, error) {
	return c.appendFrame(ctx, turn, f, nil)
}

// ConfirmStep shares the verified projection with the Loop after the marker is durable.
// ConfirmStep 在标志落盘后向循环交付校验时已组装好的上下文，避免再次读回。
func (c *Capsule) ConfirmStep(ctx context.Context, turn uint32, f Frame) (uint64, []provider.Message, error) {
	if f.Kind != StepEnd {
		return 0, nil, ErrInvalidConfig
	}
	var out []provider.Message
	seq, err := c.appendFrame(ctx, turn, f, &out)
	if err != nil {
		return 0, nil, err
	}
	return seq, out, nil
}

// appendFrame optionally returns the projection used to validate a step boundary.
// appendFrame 可将校验步骤边界时使用的投影交付调用方。
func (c *Capsule) appendFrame(ctx context.Context, turn uint32, f Frame, out *[]provider.Message) (uint64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, ErrClosed
	}
	if e := ctx.Err(); e != nil {
		return 0, e
	}
	if turn == 0 || f.TurnID == "" || f.Epoch == 0 {
		return 0, ErrInvalidConfig
	}
	switch f.Kind {
	case StepChunk, StepBegin, StepEnd, TurnBegin:
	default:
		return 0, ErrInvalidConfig
	}
	f.Version = 2
	var existing uint64
	e := c.idx.db.QueryRow("SELECT seq FROM frames WHERE sid=? AND turn_id=? AND step=? AND block=? AND kind=?", c.cfg.SessionID, f.TurnID, f.Step, f.Block, f.Kind).Scan(&existing)
	if e == nil {
		p, err := c.idx.lookupRecordPointer(existing)
		if err != nil {
			return 0, err
		}
		r, err := c.rawRecord(p)
		if err != nil {
			return 0, err
		}
		if r.Frame == nil || r.TurnSeq != turn {
			return 0, ErrShardCorrupt
		}
		a, _ := json.Marshal(r.Frame)
		b, _ := json.Marshal(f)
		if !bytes.Equal(a, b) {
			return 0, ErrShardCorrupt
		}
		if out != nil {
			*out, err = c.stepMessages(r, c.idx.db)
			if err != nil {
				return 0, err
			}
		}
		return existing, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return 0, e
	}
	var epoch uint64
	var ended int
	err := c.idx.db.QueryRow("SELECT coalesce(max(epoch),0),count(CASE WHEN kind='turn_end' THEN 1 END) FROM frames WHERE sid=? AND turn_id=?", c.cfg.SessionID, f.TurnID).Scan(&epoch, &ended)
	if err != nil {
		return 0, err
	}
	if f.Epoch < epoch || ended != 0 {
		return 0, ErrInvalidConfig
	}
	seq, err := c.idx.nextRecordSeq()
	if err != nil {
		return 0, err
	}
	r := Record{Seq: seq, SessionID: c.cfg.SessionID, TurnSeq: turn, Kind: f.Kind, Frame: &f, CreatedAt: time.Now().Unix()}
	if f.Kind == StepEnd || f.Kind == TurnBegin {
		messages, err := c.stepMessages(r, c.idx.db)
		if err != nil {
			return 0, err
		}
		if out != nil {
			*out = messages
		}
	}
	ptr, _, _, err := c.appendShardRecordLocked(0, r)
	if err != nil {
		return 0, err
	}
	if err = c.idx.insertRecord(r, ptr, ""); err != nil {
		return 0, err
	}
	return seq, nil
}
