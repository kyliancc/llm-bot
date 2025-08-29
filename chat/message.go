package chat

import "encoding/xml"

type MessageItemType int

const (
	Thinking MessageItemType = iota
	Text
	Sticker
)

type ModelMessageItem interface {
	Type() MessageItemType
}

type ThinkingItem struct {
	XMLName xml.Name `xml:"thinking"`
	Text    string   `xml:",chardata"`
}

func (ThinkingItem) Type() MessageItemType {
	return Thinking
}

type TextItem struct {
	XMLName xml.Name `xml:"text"`
	Text    string   `xml:",chardata"`
}

func (TextItem) Type() MessageItemType {
	return Text
}

type StickerItem struct {
	XMLName     xml.Name `xml:"sticker"`
	Description string   `xml:",chardata"`
}

func (StickerItem) Type() MessageItemType {
	return Sticker
}

type ModelMessage struct {
	Items []ModelMessageItem
}

func (msg *ModelMessage) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	for {
		t, err := d.Token()
		if err != nil {
			return err
		}

		switch se := t.(type) {
		case xml.StartElement:
			// 根据元素名称解析不同的类型
			switch se.Name.Local {
			case "thinking":
				var thinking ThinkingItem
				if err := d.DecodeElement(&thinking, &se); err != nil {
					return err
				}
				msg.Items = append(msg.Items, &thinking)
			case "text":
				var text TextItem
				if err := d.DecodeElement(&text, &se); err != nil {
					return err
				}
				msg.Items = append(msg.Items, &text)
			case "sticker":
				var sticker StickerItem
				if err := d.DecodeElement(&sticker, &se); err != nil {
					return err
				}
				msg.Items = append(msg.Items, &sticker)
			}
		case xml.EndElement:
			// 结束解析
			if se.Name == start.Name {
				return nil
			}
		}
	}
}

func GetMessageFromOutput(output string) (*ModelMessage, error) {
	var msg ModelMessage
	if err := xml.Unmarshal([]byte(output), &msg); err != nil {
		return nil, err
	}
	return &msg, nil
}
