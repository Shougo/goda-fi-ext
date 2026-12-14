" The registers of the source "register" (ext/source/register).
function! goda_fi#source#register#_list() abort
  let names = (has('clipboard') ? ['+', '*'] : [])
        \ + ['"'] + map(range(10), 'string(v:val)')
        \ + map(range(char2nr('a'), char2nr('z')), 'nr2char(v:val)')
        \ + ['-', '.', ':', '#', '%', '/', '=']
  let list = []
  for name in names
    try
      let info = getreginfo(name)
    catch
      continue
    endtry
    if empty(get(info, 'regcontents', []))
      continue
    endif
    call add(list, {'name': name,
          \ 'contents': map(copy(info.regcontents), {_, l -> s:strip_special(l)}),
          \ 'type': get(info, 'regtype', 'v')})
  endfor
  return list
endfunction

" {line} without the special keys of a register (a macro): K_SPECIAL (the
" byte 0x80 alone, not that of a character: "、" is E3 80 81) and its two
" bytes.
function! s:strip_special(line) abort
  if stridx(a:line, "\x80") < 0
    return a:line
  endif
  let out = []
  let skip = 0
  for c in split(a:line, '\zs')
    if skip > 0
      let skip -= len(c)
    elseif c ==# "\x80"
      let skip = 2
    else
      call add(out, c)
    endif
  endfor
  return join(out, '')
endfunction

" The history (params.clipboardHistory): the texts of the clipboard (the
" register "+) seen when the source gathers, the last first, at most {max}.
" Kept while Vim runs, also across a source of the script again (a new
" binary), not in a file.
let s:history = get(s:, 'history', [])
" The clipboard when it was last seen: added again only when it changes, not
" when a text pasted (_history_use()) went before it.
let s:seen = get(s:, 'seen', [])

" The history of {max} texts, with the clipboard now if it changed: {contents,
" type}.
function! goda_fi#source#register#_history(max) abort
  if has('clipboard')
    try
      let info = getreginfo('+')
      let contents = map(copy(get(info, 'regcontents', [])),
            \ {_, l -> s:strip_special(l)})
      if !empty(contents) && contents !=# [''] && contents !=# s:seen
        let s:seen = contents
        call filter(s:history, {_, h -> h.contents !=# contents})
        call insert(s:history,
              \ {'contents': contents, 'type': get(info, 'regtype', 'v')})
      endif
    catch
      " No clipboard (no provider of Neovim): the history as it is.
    endtry
  endif
  if len(s:history) > a:max
    call remove(s:history, a:max, -1)
  endif
  return s:history
endfunction

" The texts {texts} (pasted, to be used again) go first in the history, in
" their order; those not there are not added.
function! goda_fi#source#register#_history_use(texts) abort
  let used = []
  for text in a:texts
    for i in range(len(s:history))
      if join(s:history[i].contents, "\n") ==# text
        call add(used, remove(s:history, i))
        break
      endif
    endfor
  endfor
  let s:history = used + s:history
endfunction
