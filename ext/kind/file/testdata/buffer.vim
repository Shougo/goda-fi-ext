" For TestVimBuffers: the actions are on the buffer of the very name of the
" file, not on one whose name it is a part or a pattern of. Failures go to
" $GODA_RESULT; it says "ok" without any.
set hidden noswapfile
let s:dir = $GODA_DIR . '/'
let s:errors = []

function! s:check(name, got, want) abort
  if a:got !=# a:want
    call add(s:errors, printf('%s: got %s, want %s', a:name, string(a:got), string(a:want)))
  endif
endfunction

function! s:run() abort
  for [name, other] in [['a', 'ab'], ['[id].js', 'd.js']]
    for f in [name, other]
      call writefile([f], s:dir . f)
      execute 'edit' fnameescape(s:dir . f)
    endfor
    call setline(1, 'changed')
    let bufnr = bufnr('%')
    " Not listed any more, but still a buffer.
    execute 'bdelete' bufadd(s:dir . name)

    call s:check(name . ' modified', goda_fi#kind#file#modified(s:dir . name), v:false)
    new
    call goda_fi#kind#file#open([{'word': name, 'path': s:dir . name}], {}, {})
    call s:check(name . ' opened', getline(1), name)
    enew
    execute 'bdelete' bufadd(s:dir . name)
    call goda_fi#kind#file#buffer_delete(s:dir . name)
    call s:check(name . ' deleted', getbufline(bufnr, 1), ['changed'])
    call goda_fi#kind#file#buffer_rename(s:dir . name, s:dir . 'new')
    call s:check(name . ' renamed', bufname(bufnr), s:dir . other)
    %bwipeout!
  endfor
endfunction

try
  execute 'set runtimepath^=' . fnameescape($GODA_RTP)
  call s:run()
catch
  call add(s:errors, v:throwpoint . ': ' . v:exception)
endtry
call writefile(empty(s:errors) ? ['ok'] : s:errors, $GODA_RESULT)
qall!
