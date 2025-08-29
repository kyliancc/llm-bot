package sticker

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"os"
)

const (
	IndexPath = "stickers/index.json"
)

type Sticker struct {
	Path string `json:"path"`
	Info string `json:"info"`
}

func LoadStickers() ([]Sticker, error) {
	stickers := make([]Sticker, 0)

	if _, err := os.Stat(IndexPath); os.IsNotExist(err) {
		return stickers, nil
	}

	data, err := ioutil.ReadFile(IndexPath)
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal(data, &stickers)
	if err != nil {
		return nil, err
	}

	fmt.Printf("Loaded stickers from %s\n", IndexPath)
	return stickers, nil
}

func SaveStickers(stickers []Sticker) error {
	data, err := json.Marshal(&stickers)
	if err != nil {
		return err
	}

	err = os.WriteFile(IndexPath, data, 0644)
	if err != nil {
		return err
	}

	fmt.Printf("Saved stickers to %s\n", IndexPath)
	return nil
}
