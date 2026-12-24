package backend

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"

	"google.golang.org/protobuf/encoding/protowire"
)

// ---- 消息结构（对齐 Node / Rust 的 protobuf schema） ----

type PushFrame struct {
	SeqID           uint64
	LogID           uint64
	Service         uint64
	Method          uint64
	HeadersList     []HeadersList
	PayloadEncoding string
	PayloadType     string
	Payload         []byte
}

type HeadersList struct {
	Key   string
	Value string
}

type Response struct {
	MessagesList  []Message
	Cursor        string
	FetchInterval uint64
	Now           uint64
	InternalExt   string
	FetchType     uint32
	HeartbeatDur  uint64
	NeedAck       bool
	PushServer    string
	LiveCursor    string
}

type Message struct {
	Method  string
	Payload []byte
	MsgID   int64
	MsgType int32
}

type Common struct {
	Method     string
	MsgID      uint64
	RoomID     uint64
	CreateTime uint64
}

type Image struct {
	URLList    []string
	URI        string
	Height     int64
	Width      int64
	ImageType  int32
	Content    *ImageContent
	IsAnimated bool
}

type ImageContent struct {
	Name            string
	AlternativeText string
}

type FansClub struct {
	Data *FansClubData
}

type FansClubData struct {
	ClubName           string
	Level              int32
	UserFansClubStatus int32
	AnchorID           int64
}

type PayGrade struct {
	Level int64
}

type Text struct {
	Key            string
	DefaultPattern string
	Pieces         []TextPiece
}

type TextPiece struct {
	Type       int32
	StringVal  string
	UserValue  *TextPieceUser
	ImageValue *TextPieceImage
}

type TextPieceUser struct {
	User *User
}

type TextPieceImage struct {
	Image *Image
}

type User struct {
	ID                uint64
	ShortID           uint64
	NickName          string
	Gender            uint32
	Signature         string
	Level             uint32
	Birthday          uint64
	Telephone         string
	AvatarThumb       *Image
	AvatarMedium      *Image
	AvatarLarge       *Image
	BadgeImageList    []Image
	PayGrade          *PayGrade
	FansClub          *FansClub
	NewBadgeImageList []Image
	SecUID            string
	IDStr             string
}

type ChatMessage struct {
	Common       *Common
	User         *User
	Content      string
	RtfContent   *Text
	RtfContentV2 *Text
}

// ScreenChatMessage 飘屏弹幕（全屏滚动特效弹幕，WebcastScreenChatMessage）。
type ScreenChatMessage struct {
	Common         *Common
	User           *User
	ScreenChatType uint64
	Content        string
	Priority       uint64
	RtfContent     *Text
	RtfContentV2   *Text
}

// PrivilegeScreenChatMessage 特权飘屏弹幕（WebcastPrivilegeScreenChatMessage）。
type PrivilegeScreenChatMessage struct {
	Common                  *Common
	User                    *User
	Content                 string
	Style                   uint64
	ActivityDanmuBackground uint64
	RtfContent              *Text
	RtfContentV2            *Text
}

type EmojiChatMessage struct {
	Common         *Common
	User           *User
	EmojiID        int64
	EmojiContent   *Text
	DefaultContent string
}

type GiftMessage struct {
	Common      *Common
	GiftID      int64
	GroupCount  int64
	RepeatCount int64
	ComboCount  int64
	User        *User
	RepeatEnd   int32
	GroupID     int64
	Gift        *GiftStruct
	LogID       string
	SendType    int64
	SendTime    int64
	TraceID     string
}

type GiftStruct struct {
	Image        *Image
	Describe     string
	ID           int64
	Combo        bool
	Type         int32
	DiamondCount int32
	Name         string
	Icon         *Image
}

type MemberMessage struct {
	Common      *Common
	User        *User
	MemberCount int64
}

type LikeMessage struct {
	Common *Common
	Count  uint64
	Total  uint64
	User   *User
}

type SocialMessage struct {
	Common *Common
	User   *User
	Action uint64
}

type RoomUserSeqMessage struct {
	Common     *Common
	Total      int64
	Popularity int64
	TotalUser  int64
}

type RawProtoMessage struct {
	Method  string
	MsgID   string
	Payload []byte
}

type DecodedFrame struct {
	SeqID       uint64
	LogID       string
	PayloadType string
	Headers     map[string]string
}

type DecodedBody interface {
	isDecodedBody()
}

func (*ChatMessage) isDecodedBody()                {}
func (*ScreenChatMessage) isDecodedBody()          {}
func (*PrivilegeScreenChatMessage) isDecodedBody() {}
func (*EmojiChatMessage) isDecodedBody()           {}
func (*GiftMessage) isDecodedBody()                {}
func (*MemberMessage) isDecodedBody()              {}
func (*LikeMessage) isDecodedBody()                {}
func (*SocialMessage) isDecodedBody()              {}
func (*RoomUserSeqMessage) isDecodedBody()         {}

type DecodedMessage struct {
	Method string
	MsgID  string
	Body   DecodedBody
}

// ---- 通用 protobuf 线格式遍历 ----

func forEachField(b []byte, fn func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return protowire.ParseError(n)
		}
		b = b[n:]
		switch typ {
		case protowire.VarintType:
			v, n := protowire.ConsumeVarint(b)
			if n < 0 {
				return protowire.ParseError(n)
			}
			b = b[n:]
			if err := fn(num, typ, v, nil); err != nil {
				return err
			}
		case protowire.Fixed32Type:
			if len(b) < 4 {
				return io.ErrUnexpectedEOF
			}
			v := uint64(binary.LittleEndian.Uint32(b[:4]))
			bs := b[:4]
			b = b[4:]
			if err := fn(num, typ, v, bs); err != nil {
				return err
			}
		case protowire.Fixed64Type:
			if len(b) < 8 {
				return io.ErrUnexpectedEOF
			}
			v := binary.LittleEndian.Uint64(b[:8])
			bs := b[:8]
			b = b[8:]
			if err := fn(num, typ, v, bs); err != nil {
				return err
			}
		case protowire.BytesType:
			bs, n := protowire.ConsumeBytes(b)
			if n < 0 {
				return protowire.ParseError(n)
			}
			b = b[n:]
			if err := fn(num, typ, 0, bs); err != nil {
				return err
			}
		default:
			n := protowire.ConsumeFieldValue(num, typ, b)
			if n < 0 {
				return protowire.ParseError(n)
			}
			b = b[n:]
		}
	}
	return nil
}

// ---- 解码器 ----

func decodePushFrame(b []byte) (*PushFrame, error) {
	f := &PushFrame{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.VarintType {
				f.SeqID = v
			}
		case 2:
			if typ == protowire.VarintType {
				f.LogID = v
			}
		case 3:
			if typ == protowire.VarintType {
				f.Service = v
			}
		case 4:
			if typ == protowire.VarintType {
				f.Method = v
			}
		case 5:
			if typ == protowire.BytesType {
				h, err := decodeHeadersList(bs)
				if err != nil {
					return err
				}
				f.HeadersList = append(f.HeadersList, *h)
			}
		case 6:
			if typ == protowire.BytesType {
				f.PayloadEncoding = string(bs)
			}
		case 7:
			if typ == protowire.BytesType {
				f.PayloadType = string(bs)
			}
		case 8:
			if typ == protowire.BytesType {
				f.Payload = append([]byte(nil), bs...)
			}
		}
		return nil
	})
	return f, err
}

func decodeHeadersList(b []byte) (*HeadersList, error) {
	h := &HeadersList{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		if typ != protowire.BytesType {
			return nil
		}
		switch num {
		case 1:
			h.Key = string(bs)
		case 2:
			h.Value = string(bs)
		}
		return nil
	})
	return h, err
}

func decodeResponse(b []byte) (*Response, error) {
	r := &Response{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				m, err := decodeMessage(bs)
				if err != nil {
					return err
				}
				r.MessagesList = append(r.MessagesList, *m)
			}
		case 2:
			if typ == protowire.BytesType {
				r.Cursor = string(bs)
			}
		case 3:
			if typ == protowire.VarintType {
				r.FetchInterval = v
			}
		case 4:
			if typ == protowire.VarintType {
				r.Now = v
			}
		case 5:
			if typ == protowire.BytesType {
				r.InternalExt = string(bs)
			}
		case 6:
			if typ == protowire.VarintType {
				r.FetchType = uint32(v)
			}
		case 8:
			if typ == protowire.VarintType {
				r.HeartbeatDur = v
			}
		case 9:
			if typ == protowire.VarintType {
				r.NeedAck = v != 0
			}
		case 10:
			if typ == protowire.BytesType {
				r.PushServer = string(bs)
			}
		case 11:
			if typ == protowire.BytesType {
				r.LiveCursor = string(bs)
			}
		}
		return nil
	})
	return r, err
}

func decodeMessage(b []byte) (*Message, error) {
	m := &Message{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				m.Method = string(bs)
			}
		case 2:
			if typ == protowire.BytesType {
				m.Payload = append([]byte(nil), bs...)
			}
		case 3:
			if typ == protowire.VarintType {
				m.MsgID = int64(v)
			}
		case 4:
			if typ == protowire.VarintType {
				m.MsgType = int32(v)
			}
		}
		return nil
	})
	return m, err
}

func decodeCommon(b []byte) (*Common, error) {
	c := &Common{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				c.Method = string(bs)
			}
		case 2:
			if typ == protowire.VarintType {
				c.MsgID = v
			}
		case 3:
			if typ == protowire.VarintType {
				c.RoomID = v
			}
		case 4:
			if typ == protowire.VarintType {
				c.CreateTime = v
			}
		}
		return nil
	})
	return c, err
}

func decodeImage(b []byte) (*Image, error) {
	img := &Image{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				img.URLList = append(img.URLList, string(bs))
			}
		case 2:
			if typ == protowire.BytesType {
				img.URI = string(bs)
			}
		case 3:
			if typ == protowire.VarintType {
				img.Height = int64(v)
			}
		case 4:
			if typ == protowire.VarintType {
				img.Width = int64(v)
			}
		case 6:
			if typ == protowire.VarintType {
				img.ImageType = int32(v)
			}
		case 8:
			if typ == protowire.BytesType {
				c, err := decodeImageContent(bs)
				if err != nil {
					return err
				}
				img.Content = c
			}
		case 9:
			if typ == protowire.VarintType {
				img.IsAnimated = v != 0
			}
		}
		return nil
	})
	return img, err
}

func decodeImageContent(b []byte) (*ImageContent, error) {
	c := &ImageContent{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		if typ != protowire.BytesType {
			return nil
		}
		switch num {
		case 1:
			c.Name = string(bs)
		case 4:
			c.AlternativeText = string(bs)
		}
		return nil
	})
	return c, err
}

func decodeFansClub(b []byte) (*FansClub, error) {
	fc := &FansClub{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		if num == 1 && typ == protowire.BytesType {
			d := &FansClubData{}
			if err := forEachField(bs, func(n protowire.Number, t protowire.Type, v uint64, sb []byte) error {
				switch n {
				case 1:
					if t == protowire.BytesType {
						d.ClubName = string(sb)
					}
				case 2:
					if t == protowire.VarintType {
						d.Level = int32(v)
					}
				case 3:
					if t == protowire.VarintType {
						d.UserFansClubStatus = int32(v)
					}
				case 6:
					if t == protowire.VarintType {
						d.AnchorID = int64(v)
					}
				}
				return nil
			}); err != nil {
				return err
			}
			fc.Data = d
		}
		return nil
	})
	return fc, err
}

func decodePayGrade(b []byte) (*PayGrade, error) {
	p := &PayGrade{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		if num == 6 && typ == protowire.VarintType {
			p.Level = int64(v)
		}
		return nil
	})
	return p, err
}

func decodeUser(b []byte) (*User, error) {
	u := &User{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.VarintType {
				u.ID = v
			}
		case 2:
			if typ == protowire.VarintType {
				u.ShortID = v
			}
		case 3:
			if typ == protowire.BytesType {
				u.NickName = string(bs)
			}
		case 4:
			if typ == protowire.VarintType {
				u.Gender = uint32(v)
			}
		case 5:
			if typ == protowire.BytesType {
				u.Signature = string(bs)
			}
		case 6:
			if typ == protowire.VarintType {
				u.Level = uint32(v)
			}
		case 7:
			if typ == protowire.VarintType {
				u.Birthday = v
			}
		case 8:
			if typ == protowire.BytesType {
				u.Telephone = string(bs)
			}
		case 9:
			if typ == protowire.BytesType {
				img, err := decodeImage(bs)
				if err != nil {
					return err
				}
				u.AvatarThumb = img
			}
		case 10:
			if typ == protowire.BytesType {
				img, err := decodeImage(bs)
				if err != nil {
					return err
				}
				u.AvatarMedium = img
			}
		case 11:
			if typ == protowire.BytesType {
				img, err := decodeImage(bs)
				if err != nil {
					return err
				}
				u.AvatarLarge = img
			}
		case 21:
			if typ == protowire.BytesType {
				img, err := decodeImage(bs)
				if err != nil {
					return err
				}
				u.BadgeImageList = append(u.BadgeImageList, *img)
			}
		case 23:
			if typ == protowire.BytesType {
				pg, err := decodePayGrade(bs)
				if err != nil {
					return err
				}
				u.PayGrade = pg
			}
		case 24:
			if typ == protowire.BytesType {
				fc, err := decodeFansClub(bs)
				if err != nil {
					return err
				}
				u.FansClub = fc
			}
		case 46:
			if typ == protowire.BytesType {
				u.SecUID = string(bs)
			}
		case 61:
			if typ == protowire.BytesType {
				img, err := decodeImage(bs)
				if err != nil {
					return err
				}
				u.NewBadgeImageList = append(u.NewBadgeImageList, *img)
			}
		case 1029:
			if typ == protowire.BytesType {
				u.IDStr = string(bs)
			}
		}
		return nil
	})
	return u, err
}

func decodeText(b []byte) (*Text, error) {
	t := &Text{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				t.Key = string(bs)
			}
		case 2:
			if typ == protowire.BytesType {
				t.DefaultPattern = string(bs)
			}
		case 4:
			if typ == protowire.BytesType {
				p, err := decodeTextPiece(bs)
				if err != nil {
					return err
				}
				t.Pieces = append(t.Pieces, *p)
			}
		}
		return nil
	})
	return t, err
}

func decodeTextPiece(b []byte) (*TextPiece, error) {
	p := &TextPiece{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.VarintType {
				p.Type = int32(v)
			}
		case 11:
			if typ == protowire.BytesType {
				p.StringVal = string(bs)
			}
		case 21:
			if typ == protowire.BytesType {
				tu := &TextPieceUser{}
				if err := forEachField(bs, func(n protowire.Number, t protowire.Type, v uint64, sb []byte) error {
					if n == 1 && t == protowire.BytesType {
						u, err := decodeUser(sb)
						if err != nil {
							return err
						}
						tu.User = u
					}
					return nil
				}); err != nil {
					return err
				}
				p.UserValue = tu
			}
		case 25:
			if typ == protowire.BytesType {
				ti := &TextPieceImage{}
				if err := forEachField(bs, func(n protowire.Number, t protowire.Type, v uint64, sb []byte) error {
					if n == 1 && t == protowire.BytesType {
						img, err := decodeImage(sb)
						if err != nil {
							return err
						}
						ti.Image = img
					}
					return nil
				}); err != nil {
					return err
				}
				p.ImageValue = ti
			}
		}
		return nil
	})
	return p, err
}

func decodeChatMessage(b []byte) (*ChatMessage, error) {
	m := &ChatMessage{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				c, err := decodeCommon(bs)
				if err != nil {
					return err
				}
				m.Common = c
			}
		case 2:
			if typ == protowire.BytesType {
				u, err := decodeUser(bs)
				if err != nil {
					return err
				}
				m.User = u
			}
		case 3:
			if typ == protowire.BytesType {
				m.Content = string(bs)
			}
		case 40:
			if typ == protowire.BytesType {
				t, err := decodeText(bs)
				if err != nil {
					return err
				}
				m.RtfContent = t
			}
		case 41:
			if typ == protowire.BytesType {
				t, err := decodeText(bs)
				if err != nil {
					return err
				}
				m.RtfContentV2 = t
			}
		}
		return nil
	})
	return m, err
}

func decodeScreenChatMessage(b []byte) (*ScreenChatMessage, error) {
	m := &ScreenChatMessage{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				c, err := decodeCommon(bs)
				if err != nil {
					return err
				}
				m.Common = c
			}
		case 2:
			if typ == protowire.BytesType {
				u, err := decodeUser(bs)
				if err != nil {
					return err
				}
				m.User = u
			}
		case 3:
			if typ == protowire.VarintType {
				m.ScreenChatType = v
			}
		case 4:
			if typ == protowire.BytesType {
				m.Content = string(bs)
			}
		case 5:
			if typ == protowire.VarintType {
				m.Priority = v
			}
		case 30:
			if typ == protowire.BytesType {
				t, err := decodeText(bs)
				if err != nil {
					return err
				}
				m.RtfContent = t
			}
		case 32:
			if typ == protowire.BytesType {
				t, err := decodeText(bs)
				if err != nil {
					return err
				}
				m.RtfContentV2 = t
			}
		}
		return nil
	})
	return m, err
}

func decodePrivilegeScreenChatMessage(b []byte) (*PrivilegeScreenChatMessage, error) {
	m := &PrivilegeScreenChatMessage{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				c, err := decodeCommon(bs)
				if err != nil {
					return err
				}
				m.Common = c
			}
		case 2:
			if typ == protowire.BytesType {
				u, err := decodeUser(bs)
				if err != nil {
					return err
				}
				m.User = u
			}
		case 3:
			if typ == protowire.BytesType {
				m.Content = string(bs)
			}
		case 5:
			if typ == protowire.VarintType {
				m.Style = v
			}
		case 6:
			if typ == protowire.VarintType {
				m.ActivityDanmuBackground = v
			}
		case 7:
			if typ == protowire.BytesType {
				t, err := decodeText(bs)
				if err != nil {
					return err
				}
				m.RtfContent = t
			}
		case 8:
			if typ == protowire.BytesType {
				t, err := decodeText(bs)
				if err != nil {
					return err
				}
				m.RtfContentV2 = t
			}
		}
		return nil
	})
	return m, err
}

func decodeEmojiChatMessage(b []byte) (*EmojiChatMessage, error) {
	m := &EmojiChatMessage{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				c, err := decodeCommon(bs)
				if err != nil {
					return err
				}
				m.Common = c
			}
		case 2:
			if typ == protowire.BytesType {
				u, err := decodeUser(bs)
				if err != nil {
					return err
				}
				m.User = u
			}
		case 3:
			if typ == protowire.VarintType {
				m.EmojiID = int64(v)
			}
		case 4:
			if typ == protowire.BytesType {
				t, err := decodeText(bs)
				if err != nil {
					return err
				}
				m.EmojiContent = t
			}
		case 5:
			if typ == protowire.BytesType {
				m.DefaultContent = string(bs)
			}
		}
		return nil
	})
	return m, err
}

func decodeGiftStruct(b []byte) (*GiftStruct, error) {
	g := &GiftStruct{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				img, err := decodeImage(bs)
				if err != nil {
					return err
				}
				g.Image = img
			}
		case 2:
			if typ == protowire.BytesType {
				g.Describe = string(bs)
			}
		case 5:
			if typ == protowire.VarintType {
				g.ID = int64(v)
			}
		case 10:
			if typ == protowire.VarintType {
				g.Combo = v != 0
			}
		case 11:
			if typ == protowire.VarintType {
				g.Type = int32(v)
			}
		case 12:
			if typ == protowire.VarintType {
				g.DiamondCount = int32(v)
			}
		case 16:
			if typ == protowire.BytesType {
				g.Name = string(bs)
			}
		case 21:
			if typ == protowire.BytesType {
				img, err := decodeImage(bs)
				if err != nil {
					return err
				}
				g.Icon = img
			}
		}
		return nil
	})
	return g, err
}

func decodeGiftMessage(b []byte) (*GiftMessage, error) {
	m := &GiftMessage{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				c, err := decodeCommon(bs)
				if err != nil {
					return err
				}
				m.Common = c
			}
		case 2:
			if typ == protowire.VarintType {
				m.GiftID = int64(v)
			}
		case 4:
			if typ == protowire.VarintType {
				m.GroupCount = int64(v)
			}
		case 5:
			if typ == protowire.VarintType {
				m.RepeatCount = int64(v)
			}
		case 6:
			if typ == protowire.VarintType {
				m.ComboCount = int64(v)
			}
		case 7:
			if typ == protowire.BytesType {
				u, err := decodeUser(bs)
				if err != nil {
					return err
				}
				m.User = u
			}
		case 9:
			if typ == protowire.VarintType {
				m.RepeatEnd = int32(v)
			}
		case 11:
			if typ == protowire.VarintType {
				m.GroupID = int64(v)
			}
		case 15:
			if typ == protowire.BytesType {
				g, err := decodeGiftStruct(bs)
				if err != nil {
					return err
				}
				m.Gift = g
			}
		case 16:
			if typ == protowire.BytesType {
				m.LogID = string(bs)
			}
		case 17:
			if typ == protowire.VarintType {
				m.SendType = int64(v)
			}
		case 33:
			if typ == protowire.VarintType {
				m.SendTime = int64(v)
			}
		case 35:
			if typ == protowire.BytesType {
				m.TraceID = string(bs)
			}
		}
		return nil
	})
	return m, err
}

func decodeMemberMessage(b []byte) (*MemberMessage, error) {
	m := &MemberMessage{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				c, err := decodeCommon(bs)
				if err != nil {
					return err
				}
				m.Common = c
			}
		case 2:
			if typ == protowire.BytesType {
				u, err := decodeUser(bs)
				if err != nil {
					return err
				}
				m.User = u
			}
		case 3:
			if typ == protowire.VarintType {
				m.MemberCount = int64(v)
			}
		}
		return nil
	})
	return m, err
}

func decodeLikeMessage(b []byte) (*LikeMessage, error) {
	m := &LikeMessage{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				c, err := decodeCommon(bs)
				if err != nil {
					return err
				}
				m.Common = c
			}
		case 2:
			if typ == protowire.VarintType {
				m.Count = v
			}
		case 3:
			if typ == protowire.VarintType {
				m.Total = v
			}
		case 5:
			if typ == protowire.BytesType {
				u, err := decodeUser(bs)
				if err != nil {
					return err
				}
				m.User = u
			}
		}
		return nil
	})
	return m, err
}

func decodeSocialMessage(b []byte) (*SocialMessage, error) {
	m := &SocialMessage{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				c, err := decodeCommon(bs)
				if err != nil {
					return err
				}
				m.Common = c
			}
		case 2:
			if typ == protowire.BytesType {
				u, err := decodeUser(bs)
				if err != nil {
					return err
				}
				m.User = u
			}
		case 4:
			if typ == protowire.VarintType {
				m.Action = v
			}
		}
		return nil
	})
	return m, err
}

func decodeRoomUserSeqMessage(b []byte) (*RoomUserSeqMessage, error) {
	m := &RoomUserSeqMessage{}
	err := forEachField(b, func(num protowire.Number, typ protowire.Type, v uint64, bs []byte) error {
		switch num {
		case 1:
			if typ == protowire.BytesType {
				c, err := decodeCommon(bs)
				if err != nil {
					return err
				}
				m.Common = c
			}
		case 3:
			if typ == protowire.VarintType {
				m.Total = int64(v)
			}
		case 6:
			if typ == protowire.VarintType {
				m.Popularity = int64(v)
			}
		case 7:
			if typ == protowire.VarintType {
				m.TotalUser = int64(v)
			}
		}
		return nil
	})
	return m, err
}

// ---- 帧解码 ----

func gunzip(data []byte) ([]byte, bool) {
	r, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	out, err := io.ReadAll(r)
	if err != nil {
		return nil, false
	}
	return out, true
}

func parseFrame(buf []byte) (*PushFrame, DecodedFrame, []byte, bool) {
	frame, err := decodePushFrame(buf)
	if err != nil {
		return nil, DecodedFrame{}, nil, false
	}
	headers := make(map[string]string, len(frame.HeadersList))
	for _, h := range frame.HeadersList {
		if h.Key != "" {
			headers[h.Key] = h.Value
		}
	}
	payload := append([]byte(nil), frame.Payload...)
	info := DecodedFrame{
		SeqID:       frame.SeqID,
		LogID:       strconv.FormatUint(frame.LogID, 10),
		PayloadType: frame.PayloadType,
		Headers:     headers,
	}
	if headers["compress_type"] == "gzip" {
		if unzipped, ok := gunzip(payload); ok {
			payload = unzipped
		} else {
			return frame, info, nil, true
		}
	}
	return frame, info, payload, true
}

// DecodeFrame 解码一帧 → 帧信息 + 原始消息列表。
func DecodeFrame(buf []byte) (DecodedFrame, []RawProtoMessage) {
	_, info, payload, ok := parseFrame(buf)
	if !ok {
		return DecodedFrame{}, nil
	}
	var messages []RawProtoMessage
	if info.PayloadType == "msg" || info.PayloadType == "push" {
		if resp, err := decodeResponse(payload); err == nil {
			for _, m := range resp.MessagesList {
				if m.Method == "" {
					continue
				}
				msgID := ""
				if m.MsgID != 0 {
					msgID = strconv.FormatInt(m.MsgID, 10)
				}
				messages = append(messages, RawProtoMessage{
					Method:  m.Method,
					MsgID:   msgID,
					Payload: m.Payload,
				})
			}
		}
	}
	return info, messages
}

// DecodeMessageBody 按 method 解码消息体。
func DecodeMessageBody(msg *RawProtoMessage) (*DecodedMessage, bool) {
	var body DecodedBody
	var err error
	switch msg.Method {
	case "WebcastChatMessage":
		var m *ChatMessage
		m, err = decodeChatMessage(msg.Payload)
		if err == nil {
			body = m
		}
	case "WebcastScreenChatMessage":
		var m *ScreenChatMessage
		m, err = decodeScreenChatMessage(msg.Payload)
		if err == nil {
			body = m
		}
	case "WebcastPrivilegeScreenChatMessage":
		var m *PrivilegeScreenChatMessage
		m, err = decodePrivilegeScreenChatMessage(msg.Payload)
		if err == nil {
			body = m
		}
	case "WebcastContentOpenPriScreenChatMessage":
		var m *PrivilegeScreenChatMessage
		m, err = decodePrivilegeScreenChatMessage(msg.Payload)
		if err == nil {
			body = m
		}
	case "WebcastEmojiChatMessage":
		var m *EmojiChatMessage
		m, err = decodeEmojiChatMessage(msg.Payload)
		if err == nil {
			body = m
		}
	case "WebcastGiftMessage":
		var m *GiftMessage
		m, err = decodeGiftMessage(msg.Payload)
		if err == nil {
			body = m
		}
	case "WebcastMemberMessage":
		var m *MemberMessage
		m, err = decodeMemberMessage(msg.Payload)
		if err == nil {
			body = m
		}
	case "WebcastLikeMessage":
		var m *LikeMessage
		m, err = decodeLikeMessage(msg.Payload)
		if err == nil {
			body = m
		}
	case "WebcastSocialMessage":
		var m *SocialMessage
		m, err = decodeSocialMessage(msg.Payload)
		if err == nil {
			body = m
		}
	case "WebcastRoomUserSeqMessage":
		var m *RoomUserSeqMessage
		m, err = decodeRoomUserSeqMessage(msg.Payload)
		if err == nil {
			body = m
		}
	default:
		return nil, false
	}
	if err != nil || body == nil {
		return nil, false
	}
	return &DecodedMessage{Method: msg.Method, MsgID: msg.MsgID, Body: body}, true
}

// DecodeAckInfo 从帧中提取 ack 信息（logId, needAck, internalExt）。
func DecodeAckInfo(buf []byte) (string, bool, string) {
	frame, _, payload, ok := parseFrame(buf)
	if !ok || frame == nil {
		return "", false, ""
	}
	logID := strconv.FormatUint(frame.LogID, 10)
	resp, err := decodeResponse(payload)
	if err == nil && len(payload) > 0 {
		return logID, resp.NeedAck, resp.InternalExt
	}
	return logID, false, ""
}

func appendVarintField(b []byte, num protowire.Number, v uint64) []byte {
	b = protowire.AppendTag(b, num, protowire.VarintType)
	return protowire.AppendVarint(b, v)
}

func appendBytesField(b []byte, num protowire.Number, v []byte) []byte {
	b = protowire.AppendTag(b, num, protowire.BytesType)
	return protowire.AppendBytes(b, v)
}

func appendStringField(b []byte, num protowire.Number, v string) []byte {
	b = protowire.AppendTag(b, num, protowire.BytesType)
	return protowire.AppendString(b, v)
}

// EncodeHBFrame 心跳帧：PushFrame(payload_type = "hb")。
func EncodeHBFrame() []byte {
	var b []byte
	b = appendStringField(b, 7, "hb")
	return b
}

// EncodeAckFrame ack 帧：PushFrame(logId, payload_type = "ack", payload = internalExt)。
func EncodeAckFrame(logID string, internalExt string) []byte {
	var v uint64
	if logID != "" {
		v, _ = strconv.ParseUint(logID, 10, 64)
	}
	var b []byte
	if v != 0 {
		b = appendVarintField(b, 2, v)
	}
	b = appendStringField(b, 7, "ack")
	b = appendBytesField(b, 8, []byte(internalExt))
	return b
}

var _ = fmt.Sprintf
