import {el,button,link,text,field,notice} from './controls.js';

const ENTRY='SKILL.md';
const LIMIT=1024*1024;
const encoder=new TextEncoder();
const leaf=p=>p.slice(p.lastIndexOf('/')+1);
const parent=p=>p.includes('/')?p.slice(0,p.lastIndexOf('/')):'';
const within=(p,dir)=>p===dir||p.startsWith(dir+'/');

function toBase64(blob) {
  return new Promise((resolve,reject)=>{
    const reader=new FileReader();
    reader.onload=()=>resolve(String(reader.result).split(',')[1]);
    reader.onerror=()=>reject(Error('文件读取失败'));
    reader.readAsDataURL(blob);
  });
}

function validatePath(path) {
  if(!path || encoder.encode(path).length>255 || /[\\:\u0000-\u001f\u007f]/u.test(path) ||
     path.split('/').some(p=>!p || p==='.' || p==='..')){
    throw Error('请输入有效的相对路径，例如 references/纪要模板.md');
  }
}

export function skillFilePath(route,path) {
  return path&&path!==ENTRY?route+'?file='+encodeURIComponent(path):route;
}

function actionMenu(label,actions,summaryText) {
  const summary=el('summary',{},label);
  const menu=el('details',{class:'sf-menu'},summary,
    el('div',{class:'sf-menu-items'},summaryText,...actions.map(([name,run])=>button(name,()=>{
      menu.open=false;summary.focus({preventScroll:true});run();
    }))));
  menu.onkeydown=event=>{
    if(menu.open&&event.key==='Escape'){menu.open=false;summary.focus();event.stopPropagation();}
  };
  return menu;
}

export function skillFiles({instructions='',attachments=[],path,editable=false,storage=false,readText,download,renderMarkdown,editPath}) {
  const notify=()=>node.dispatchEvent(new Event('change',{bubbles:true}));
  const snapshots=new WeakMap();
  const rootFile={path:ENTRY,value:instructions,changed:false};
  const files=[rootFile,...attachments.map(f=>({path:f.path,source:f.path,size:f.size,media:f.media_type||''}))];
  let active=files.find(file=>file.path===path)||rootFile;
  const stagedFolders=new Set(), collapsed=new Set(), opened=[active];
  let target=parent(active.path), pending=null;
  const tree=el('nav',{class:'sf-tree','aria-label':'文件目录'});
  const tabs=el('div',{class:'sf-tabs','aria-label':'打开的文件'});
  const pane=el('div',{class:'sf-pane'});
  const error=notice(), actionBox=el('div',{class:'sf-path-action',hidden:true});
  const targetLabel=el('small', {class:'sf-location'});
  const upload=el('input',{type:'file',multiple:true,hidden:true,'aria-label':'选择上传文件'});
  const replace=el('input',{type:'file',hidden:true,'aria-label':'选择替换文件'});
  function folders() {
    const dirs=new Set(stagedFolders);
    for(const path of [...files.map(f=>f.path),...stagedFolders]){
      for(let dir=parent(path);dir;dir=parent(dir))dirs.add(dir);
    }
    return dirs;
  }
  function check(path,ignore=null) {
    validatePath(path);
    const paths=files.filter(f=>f!==ignore).map(f=>f.path);
    if(paths.some(p=>within(path,p)||within(p,path)) ||
        folders().has(path))throw Error('该路径已有同名文件或目录');

  }
  function reveal(path){for(let dir=parent(path);dir;dir=parent(dir))collapsed.delete(dir);}
  function closeAction(){pending=null;actionBox.replaceChildren();actionBox.hidden=true;}
  function openFile(file) {
    active=file;target=parent(file.path);reveal(file.path);
    if(!opened.includes(file))opened.push(file);
    closeAction();error.textContent='';paint();
  }
  function paintNav(){
    const dirs=folders();
    if(target && !dirs.has(target))target='';
    targetLabel.textContent=target||'根目录';
    tree.replaceChildren();
    if(editable)tree.append(button('根目录',()=>{target='';paintNav();},'sf-root'));
    function branch(dir) {
      const group=el('ul');
      const children=[...dirs].filter(p=>parent(p)===dir).sort();
      for(const path of children){
        const expanded=!collapsed.has(path);
        const folder=el('button',{type:'button',class:'sf-dir','aria-expanded':String(expanded),title:path,
          onclick:()=>{target=path;if(expanded)collapsed.add(path);else collapsed.delete(path);paintNav();}},
          el('span',{'aria-hidden':'true'},expanded?'▾':'▸'),leaf(path)+'/');
        const li=el('li',{},folder);
        if(expanded)li.append(branch(path));
        group.append(li);
      }
      for(const file of files.filter(f=>f!==rootFile&&parent(f.path)===dir).sort((a,b)=>a.path.localeCompare(b.path))){
        const item=button(leaf(file.path),()=>openFile(file),'sf-file');
        item.title=file.path;item.setAttribute('aria-current',file===active?'true':'false');
        group.append(el('li',{},item));
      }
      return group;
    }
    const main=button(ENTRY,()=>openFile(rootFile),'sf-file sf-entry');
    main.setAttribute('aria-current',rootFile===active?'true':'false');
    if(files.length>1||dirs.size){
      tree.append(main,el('p',{class:'sf-secondary-label'},'附属文件'),branch(''));
    }else tree.append(main);
    tabs.hidden=opened.length<2;
    tabs.replaceChildren();
    for(const file of opened){
      const tab=el('div',{class:'sf-tab'});
      const pick=button(leaf(file.path),()=>openFile(file),'sf-pick');
      pick.title=file.path;pick.setAttribute('aria-label',file.path);
      pick.setAttribute('aria-current',file===active?'page':'false');
      if(file.changed)pick.append(el('span',{class:'sf-mark','aria-label':'未保存'},'●'));
      tab.append(pick);
      if(opened.length>1){
        const close=button('×',()=>{
          const i=opened.indexOf(file);opened.splice(i,1);
          if(active===file)openFile(opened[Math.max(0,i-1)]);else paintNav();
        },'sf-close');
        close.setAttribute('aria-label','关闭标签 '+file.path);tab.append(close);
      }
      tabs.append(tab);
    }
  }
  function pathAction(kind,file=null){
    closeAction();error.textContent='';
    const input=text(kind==='rename'?file.path:target?target+'/':'');
    input.placeholder=kind==='folder'?'references':'references/纪要模板.md';
    const ok=button('确定',()=>{
      try{
        const path=input.value.trim();
        if(kind==='rename'&&path===file.path){closeAction();return;}
        check(path,file);
        if(kind==='folder'){
          stagedFolders.add(path);target=path;reveal(path+'/file');closeAction();paintNav();
        }else if(kind==='rename'){
          file.path=path;file.changed=true;openFile(file);notify();
        }else{
          if(files.length>=65)throw Error('每版最多 64 个附属文件');
          const created={path,value:'',changed:true,modified:true};files.push(created);openFile(created);notify();
          pane.querySelector('textarea')?.focus();
        }
        error.textContent='';
      }catch(e){error.textContent=e.message;}
    });
    input.onkeydown=e=>{
      if(e.key==='Enter'){e.preventDefault();ok.click();}
      if(e.key==='Escape'){e.preventDefault();closeAction();}
    };
    pending=kind;
    actionBox.hidden=false;
    actionBox.replaceChildren(field(kind==='folder'?'目录路径':'文件路径（含文件名与后缀）',input),
      ...(kind==='folder'?[el('small',{},'目录随其中的文件一起保存。')]:[]),
      el('div',{class:'actions'},ok,button('取消',closeAction)));
    input.focus();if(kind==='rename')input.select();
  }
  function binaryMedia(file){
    return /^(image\/(?!svg)|audio\/|video\/|application\/(pdf|zip|vnd\.(ms-|openxmlformats)))/i.test(file.media||'');
  }
  function load(file){
    if(file.loading)return;
    const version=file.version||0;
    const task=file.upload?file.upload.arrayBuffer().then(bytes=>{
      try{const value=new TextDecoder('utf-8',{fatal:true,ignoreBOM:true}).decode(bytes);return value.includes('\u0000')?null:value;}
      catch{return null;}
    }):readText(file.source);
    file.loading=task;
    task.then(value=>{
      if((file.version||0)!==version)return;
      if(value===null)file.binary=true;else file.value=value;
    }).catch(e=>{if((file.version||0)===version){if(e.message.includes('不支持文本预览'))file.binary=true;else file.failed=e.message;}}).finally(()=>{
      if(file.loading===task){delete file.loading;if(active===file)paintPane();}
    });
  }
  async function previewFile(file,container){
    if(!file.value.trim()){
      container.replaceChildren(el('p',{class:'muted'},'文件暂无内容'));
      return;
    }
    try{
      const html=await renderMarkdown(file.value);
      if(!pane.contains(container))return;
      const template=document.createElement('template');
      template.innerHTML=html;
      for(const image of template.content.querySelectorAll('img'))image.replaceWith(document.createTextNode(image.alt));
      const base=new URL(file.path.split('/').map(encodeURIComponent).join('/'),'https://skill.invalid/');
      for(const anchor of template.content.querySelectorAll('a[href]')){
        try{
          const url=new URL(anchor.getAttribute('href'),base);
          if(url.origin===base.origin){
            const local=files.find(entry=>entry.path===decodeURIComponent(url.pathname.slice(1)));
            if(!local)throw Error();
            const anchorId=decodeURIComponent(url.hash.slice(1));
            anchor.href='#';
            anchor.onclick=event=>{
              event.preventDefault();
              if(local!==file||!url.hash){openFile(local);return;}
              [...container.querySelectorAll('[id]')].find(heading=>heading.id===anchorId)?.scrollIntoView({block:'nearest'});
            };
          }else{
            if(!['http:','https:'].includes(url.protocol))throw Error();
            anchor.href=url.href;anchor.target='_blank';anchor.rel='noopener noreferrer';
          }
        }catch{anchor.replaceWith(...anchor.childNodes);}
      }
      container.replaceChildren(template.content);
    }catch(err){
      if(pane.contains(container))container.replaceChildren(el('p',{class:'notice'},err.message),
        button('重试',()=>previewFile(file,container)));
    }
  }
  function paintPane(){
    const file=active, actions=el('div',{class:'step-actions'});
    const isMarkdown=/\.(?:md|markdown)$/i.test(file.path);
    if(editPath){
      const edit=link('编辑',editPath(file.path),'sf-edit-link');
      actions.append(isMarkdown?el('div',{class:'sf-view-switch',role:'group','aria-label':'文件视图'},
        el('span',{class:'sf-current-preview'},'预览'),edit):edit);
    }
    if(file!==rootFile){
      if(file.source&&!editable)actions.append(button('下载',async()=>{try{await download(file.source);}catch(e){error.textContent=e.message;}}));
      if(editable){
        actions.append(actionMenu('文件操作',[
          ['重命名 / 移动',()=>pathAction('rename',file)],
          ['替换文件',()=>replace.click()],['移除',()=>{
            files.splice(files.indexOf(file),1);opened.splice(opened.indexOf(file),1);
            openFile(opened.at(-1)||rootFile);notify();
          }]]));
      }
    }
    pane.replaceChildren(el('header',{class:'sf-pane-head'},el('strong',{},file.path),actions));
    if(file.binary || (file.value===undefined && binaryMedia(file))){
      pane.append(el('p',{class:'sf-state'},'二进制文件 · '+(file.size||0)+' B'));return;
    }
    if(file.failed){
      pane.append(el('div',{class:'sf-state'},file.failed,button('重试',()=>{delete file.failed;paintPane();})));return;
    }
    if(file.value===undefined){pane.append(el('p',{class:'sf-state'},'正在读取文件…'));load(file);return;}
    if(isMarkdown){
      const preview=file.preview??!editable;
      const toggle=(label,enabled)=>{
        const control=button(label,()=>{
          file.preview=enabled;paintPane();
          if(enabled)pane.querySelector('.sf-view-switch [aria-pressed=true]')?.focus({preventScroll:true});
          else pane.querySelector('textarea,.sf-plain')?.focus({preventScroll:true});
        });
        control.setAttribute('aria-pressed',String(preview===enabled));
        return control;
      };
      if(!editPath)actions.prepend(el('div',{class:'sf-view-switch',role:'group','aria-label':'文件视图'},
        toggle('预览',true),toggle(editable?'编辑':'源码',false)));
      if(preview){
        const rendered=el('div',{class:'sf-markdown markdown-preview'},el('p',{class:'muted'},'正在渲染预览…'));
        pane.append(rendered);void previewFile(file,rendered);return;
      }
    }
    if(!editable){pane.append(el('pre',{class:'sf-plain',tabindex:'0'},file.value));return;}
    const editor=el('textarea',{'aria-label':'文件内容 '+file.path,spellcheck:false,
      placeholder:file===rootFile?'说明这个 Skill 的适用场景、操作步骤和需要读取的资料。':'在此编辑文件内容。'});
    editor.value=file.value;
    editor.oninput=()=>{
      file.value=editor.value;
      if(!file.modified){file.modified=true;file.changed=true;paintNav();}
    };
    pane.append(editor);
  }
  function paint(){paintNav();paintPane();}
  function replaceWith(file,blob){
    file.version=(file.version||0)+1;delete file.loading;delete file.value;delete file.failed;delete file.binary;
    file.upload=blob;file.size=blob.size;file.media=blob.type;file.changed=true;file.modified=false;
  }
  upload.onchange=()=>{
    try{
      const blobs=[...upload.files];
      if(files.length+blobs.length>65)throw Error('每版最多 64 个附属文件');
      const queue=blobs.map(blob=>{
        const path=(target?target+'/':'')+blob.name;check(path);
        if(blob.size>LIMIT)throw Error(blob.name+' 超过 1 MiB');return {path,blob};
      });
      if(new Set(queue.map(x=>x.path)).size!==queue.length)throw Error('上传文件路径重复');
      for(const {path,blob} of queue){const file={path};replaceWith(file,blob);files.push(file);}
      if(queue.length){openFile(files.at(-1));notify();}
    }catch(e){error.textContent=e.message;}finally{upload.value='';}
  };
  replace.onchange=()=>{
    const blob=replace.files[0];replace.value='';if(!blob)return;
    if(blob.size>LIMIT){error.textContent='文件超过 1 MiB';return;}
    replaceWith(active,blob);openFile(active);notify();
  };
  const add=editable&&storage?actionMenu('添加',[
    ['新建文件',()=>pathAction('file')],['新建目录',()=>pathAction('folder')],['上传文件',()=>upload.click()]
  ],targetLabel):null;
  const nav=el('div',{class:'sf-nav'},el('div',{class:'sf-nav-head'},el('strong',{},'文件目录'),add),tree);
  const layout=el('div',{class:'sf-layout'},nav,el('div',{class:'sf-main'},tabs,pane));
  const node=el('section',{class:'skill-files','aria-label':'Skill 文件'},upload,replace,actionBox,error,layout);
  if(editable && !storage)node.append(el('p',{class:'muted'},'配置私有存储后可添加附属文件。'));
  paint();
  return {
    node,
    pending:()=>pending,
    currentPath:()=>active.path,
    setInstructions(value){rootFile.value=value;rootFile.modified=true;rootFile.changed=true;rootFile.preview=false;openFile(rootFile);},
    replaceFiles(entries){
      files.length=opened.length=1;opened[0]=rootFile;
      stagedFolders.clear();
      for(const {path,blob} of entries){
        check(path);const file={path};replaceWith(file,blob);files.push(file);
      }
      openFile(rootFile);notify();
    },
    committed(sent){
      rootFile.changed=rootFile.modified=rootFile.value!==sent.instructions;
      // A rename while saving must refer to the newly acknowledged path on the next PUT.
      for(const {file,path,upload,value} of snapshots.get(sent.files)||[]){
        if(!files.includes(file))continue;
        file.source=path;
        if(file.upload===upload&&file.value===value){
          delete file.upload;
          file.modified=false;
          file.changed=file.path!==path;
        }
      }
      paintNav();
    },
    async read(strict=false){
      if(strict&&pending)throw Error('请先确定或取消文件路径的修改');
      if(strict&&!rootFile.value.trim()){rootFile.preview=false;openFile(rootFile);throw Error('请填写 SKILL.md 的使用说明');}
      const instructions=rootFile.value;
      const entries=files.slice(1).map(file=>({file,...file}));
      const output=[];
      for(const {path,source,modified,upload,value} of entries){
        if(modified||upload){
          const blob=modified?new Blob([value],{type:'text/plain;charset=utf-8'}):upload;
          if(blob.size>LIMIT)throw Error(path+' 超过 1 MiB');
          output.push({path,content:await toBase64(blob)});
        }else{
          output.push(path===source?{path}:{path,source_path:source});
        }
      }
      snapshots.set(output,entries);
      return {instructions,files:output};
    }
  };
}
