package assets

import (
	"bytes"
	_ "embed"
	"image"
	_ "image/png"
	"sync"
)

//go:embed ICE_BATH_SQUARE_LOGO.png
var squareLogoPNG []byte

//go:embed ICE_BATH_BANNER_TEXT_WHITE.png
var bannerTextWhitePNG []byte

//go:embed ICE_BATH_BANNER_TEXT_BLACK.png
var bannerTextBlackPNG []byte

func decodePNG(data []byte) image.Image {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return image.NewNRGBA(image.Rect(0, 0, 1, 1))
	}
	return img
}

// SquareLogo returns the decoded Icebath square emblem.
var SquareLogo = sync.OnceValue(func() image.Image {
	return decodePNG(squareLogoPNG)
})

// BannerWordmarkDark returns the white Icebath wordmark for dark themes.
var BannerWordmarkDark = sync.OnceValue(func() image.Image {
	return decodePNG(bannerTextWhitePNG)
})

// BannerWordmarkLight returns the black Icebath wordmark for light themes.
var BannerWordmarkLight = sync.OnceValue(func() image.Image {
	return decodePNG(bannerTextBlackPNG)
})
