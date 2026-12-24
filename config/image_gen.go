package config

import (
	"fmt"

	"github.com/programming-pupil/kernel-codex/imagegen"
)

// Lesson 69: the feature image_generation says whether the model may have
// pictures made, and [tools.image_gen] how. All four keys are kcodex's
// own: Codex has the model that draws in its code, and leaves the rest to
// the server.

// ImageGenConfig is the [tools.image_gen] table.
type ImageGenConfig struct {
	// Model draws the pictures. Not set: codexapi.DefaultImageModel.
	Model string `toml:"model"`
	// Quality is how good they are, and what they cost. Not set: medium.
	Quality string `toml:"quality" enum:"low,medium,high,xhigh,max,auto"`
	// Size is "auto", or the pixels: "1024x1024". Not set: auto.
	Size string `toml:"size"`
	// MaxPerTurn is how many a turn may ask for. Not set: 10.
	MaxPerTurn int `toml:"max_per_turn"`
}

// ImageGen is [tools.image_gen] as package imagegen has it, without a
// directory: that is no setting.
func (v Values) ImageGen() imagegen.Config {
	t := v.Tools.ImageGen
	return imagegen.Config{Model: t.Model, Quality: t.Quality, Size: t.Size, MaxPerTurn: t.MaxPerTurn}
}

// checkImageGen checks what checkEnums does not, whether or not the
// feature is on.
func (s *Stack) checkImageGen(v Values) error {
	if err := v.ImageGen().Check(); err != nil {
		key, value := "tools.image_gen.size", any(v.Tools.ImageGen.Size)
		if v.Tools.ImageGen.MaxPerTurn < 0 {
			key, value = "tools.image_gen.max_per_turn", int64(v.Tools.ImageGen.MaxPerTurn)
		}
		return fmt.Errorf("config: %s = %s%s: %w", key, Format(value), s.from(key), err)
	}
	return nil
}
