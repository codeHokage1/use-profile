# use-profile, terminal side: each terminal follows its folder's account, or the one set with `use-profile <name>`.
# `use-profile install` adds the line in ~/.zshrc that reads this file.
# The path is spelled out in each function: Claude Code's own shell copies functions but not variables.
_use_profile_apply() {
  [ -x "${USE_PROFILE_HOME:-$HOME/.use-profile}/bin/use-profile" ] || return 0 # uninstalled while this terminal was open
  local out before="$CLAUDE_PROFILE"
  out="$("${USE_PROFILE_HOME:-$HOME/.use-profile}/bin/use-profile" env "${@:#--start}")" || return 1
  eval "$out"
  if [ "$1" != --start ] && [ "$before" != "$CLAUDE_PROFILE" ] && [ -t 1 ]; then
    "${USE_PROFILE_HOME:-$HOME/.use-profile}/bin/use-profile" notice "$before"
  fi
}

use-profile() {
  local bin="${USE_PROFILE_HOME:-$HOME/.use-profile}/bin/use-profile"
  case "$1" in
    "")
      if [ -n "$CLAUDE_PROFILE_PIN" ]; then echo "This terminal uses $CLAUDE_PROFILE_LABEL (set with use-profile)."
      else echo "This terminal uses $CLAUDE_PROFILE_LABEL (follows the folder)."; fi ;;
    default)
      _use_profile_apply default || return 1
      echo "This terminal follows the folder again: $CLAUDE_PROFILE_LABEL." ;;
    *)
      if "$bin" profiles --has "$1"; then
        _use_profile_apply "$1" || return 1
        echo "This terminal uses $CLAUDE_PROFILE_LABEL. Other terminals are unchanged."
      else "$bin" "$@"; fi ;;
  esac
}

claude() {
  local bin="${USE_PROFILE_HOME:-$HOME/.use-profile}/bin/use-profile"
  if [ -x "$bin" ]; then "$bin" claude "$@"; else command claude "$@"; fi
}

# A new terminal says once if its folder's tool logins aren't the main account's. Not before the first prompt: some prompt themes object.
_use_profile_first_prompt() {
  add-zsh-hook -d precmd _use_profile_first_prompt
  [ -t 1 ] && [ -x "${USE_PROFILE_HOME:-$HOME/.use-profile}/bin/use-profile" ] && "${USE_PROFILE_HOME:-$HOME/.use-profile}/bin/use-profile" notice
}

autoload -Uz add-zsh-hook
add-zsh-hook chpwd _use_profile_apply
add-zsh-hook precmd _use_profile_first_prompt
_use_profile_apply --start
