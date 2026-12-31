package codex

import (
	"slices"
	"strings"
)

// The command line of Codex, as of 0.180.0: what means the same when the
// terminal shows a server. With anything else Codex runs as it always did.
var (
	// Options without a value, and those with one.
	alone = []string{"--approve-for-me", "--no-alt-screen", "--last", "--all", "--include-non-interactive"}
	takes = []string{"--ask-for-approval", "--image", "--model", "--sandbox", "-a", "-i", "-m", "-s"}
	// The server gets these too.
	shared = []string{"--config", "--disable", "--enable", "-c"}
	// These say what Codex may do, as do the settings that begin like this. When
	// it resumes a conversation of a server, the terminal ends with an error.
	permits  = []string{"--approve-for-me", "--ask-for-approval", "--sandbox", "-a", "-s"}
	permitBy = []string{"approval", "default_permissions", "permissions", "sandbox"}
)

// request is what a command line asks for.
type request struct {
	// server are the options that the server gets as well.
	server []string
	// conversation is the one to go on with, if it is named by its ID.
	conversation string
}

// understand reads the arguments of a Codex. It fails for one that shows no
// conversation, such as codex exec, and for what is not known.
func understand(args []string) (r request, ok bool) {
	verb := "" // resume or fork
	words, permitted := 0, false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break // a prompt
		}
		if strings.HasPrefix(arg, "-") {
			name, value, joined := strings.Cut(arg, "=")
			permitted = permitted || slices.Contains(permits, name)
			switch {
			case arg == "--strict-config":
				r.server = append(r.server, arg)
			case slices.Contains(alone, arg):
			case !slices.Contains(takes, name) && !slices.Contains(shared, name):
				return r, false
			case !joined && i+1 >= len(args):
				return r, false
			default:
				if !joined {
					i++
					value = args[i]
				}
				if slices.Contains(shared, name) {
					r.server = append(r.server, name, value)
				}
				if name == "-c" || name == "--config" {
					permitted = permitted || slices.ContainsFunc(permitBy, func(key string) bool { return strings.HasPrefix(value, key) })
				}
			}
			continue
		}
		words++
		switch {
		case words == 1 && (arg == "resume" || arg == "fork"):
			verb = arg
		case words == 1 && isWord(arg):
			return r, false // a command, or a prompt that looks like one
		case words == 2 && verb == "resume" && isThread(arg):
			r.conversation = arg
		}
	}
	return r, verb != "resume" || !permitted
}

func isWord(arg string) bool {
	return strings.Trim(arg, "abcdefghijklmnopqrstuvwxyz-") == ""
}

// isThread tells the ID of a conversation, which is a UUID.
func isThread(id string) bool {
	return len(id) == 36 && strings.Trim(id, "0123456789abcdefABCDEF-") == ""
}
