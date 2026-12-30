# Runs do_install, and shows that it is alive: vendors' installers download
# hundreds of megabytes without printing a thing. Written for bash 3.2.
install_with_progress() {
  local work log mark pid code=0 seen=0 total now=0 kb=0 max=0 tick=0 start=$SECONDS temp frames='|/-\'
  work=$(mktemp -d) || { do_install; return; }
  log=$work/log mark=$work/mark
  : >"$log"; : >"$mark"
  temp=$(getconf DARWIN_USER_TEMP_DIR 2>/dev/null) || temp=${TMPDIR:-/tmp}
  temp=${temp%/}
  set -m # its own process group, so that all of it can be stopped
  do_install >"$log" 2>&1 </dev/null &
  pid=$!
  set +m
  trap 'kill -TERM -- "-$pid" 2>/dev/null; rm -rf "$work"; printf "\r\033[KStopped. Nothing is set up yet.\n"; exit 130' INT TERM HUP
  while kill -0 "$pid" 2>/dev/null; do
    total=$(wc -l <"$log")
    if [ "$total" -gt "$seen" ]; then
      [ -t 1 ] && printf '\r\033[K'
      sed -n "$((seen + 1)),$((total))p" "$log"
      seen=$((total))
    fi
    if [ -t 1 ]; then
      # What the installers have put in the places they download to.
      if [ $((tick % 4)) = 0 ]; then
        kb=$(find "$temp"/tmp.* "$temp"/grok-unified-install.* "$HOME/.claude/downloads" "$HOME/.cache/antigravity/staging" \
          -maxdepth 2 -type f -newer "$mark" -exec du -k {} + 2>/dev/null | awk '{ s += $1 } END { print s + 0 }')
        [ "$kb" -gt "$max" ] && max=$kb
      fi
      now=$((SECONDS - start))
      printf '\r\033[K%s Installing: %d MB so far, %d:%02d' "${frames:$((tick % 4)):1}" $((max / 1024)) $((now / 60)) $((now % 60))
      tick=$((tick + 1))
    fi
    sleep 0.25
  done
  wait "$pid" || code=$?
  trap - INT TERM HUP
  [ -t 1 ] && printf '\r\033[K'
  tail -n "+$((seen + 1))" "$log"
  rm -rf "$work"
  now=$((SECONDS - start))
  [ "$code" = 0 ] && printf '\nInstalled in %d:%02d.\n' $((now / 60)) $((now % 60))
  return "$code"
}
