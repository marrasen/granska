package issues

import "strings"

// emojis are those that may be given to a comment here, by GitLab's names. GitLab knows more; they show by their names.
var emojis = func() map[string]string {
	out := map[string]string{}
	f := strings.Fields(`thumbsup 👍 thumbsdown 👎 clap 👏 wave 👋 raised_hands 🙌 ok_hand 👌 muscle 💪 pray 🙏 point_up_2 👆 point_down 👇
		smile 😄 laughing 😆 joy 😂 slight_smile 🙂 wink 😉 blush 😊 heart_eyes 😍 sunglasses 😎 thinking 🤔 neutral_face 😐 confused 😕
		disappointed 😞 cry 😢 sob 😭 open_mouth 😮 scream 😱 rage 😡 sweat_smile 😅 tada 🎉 rocket 🚀 eyes 👀 fire 🔥 sparkles ✨
		star ⭐ zap ⚡ bulb 💡 trophy 🏆 gift 🎁 100 💯 white_check_mark ✅ x ❌ question ❓ exclamation ❗ bug 🐛 snail 🐌 turtle 🐢
		robot 🤖 ghost 👻 skull 💀 poop 💩 coffee ☕ beers 🍻 cake 🍰 pizza 🍕 hourglass ⌛ lock 🔒 key 🔑 memo 📝 mag 🔍 wrench 🔧
		hammer 🔨 construction 🚧 rotating_light 🚨 bell 🔔 pushpin 📌 package 📦 art 🎨 rainbow 🌈 heart ❤️ broken_heart 💔 warning ⚠️`)
	for i := 0; i+1 < len(f); i += 2 {
		out[f[i]] = f[i+1]
	}
	return out
}()

// Emoji is the emoji of a name of GitLab's, or the name between colons.
func Emoji(name string) string {
	if e := emojis[name]; e != "" {
		return e
	}
	return ":" + name + ":"
}

// EmojiName is GitLab's name for an emoji, as [Emoji] writes them, or "".
func EmojiName(text string) string {
	if n, ok := strings.CutPrefix(text, ":"); ok {
		return strings.TrimSuffix(n, ":")
	}
	for n, e := range emojis {
		if e == text {
			return n
		}
	}
	return ""
}
