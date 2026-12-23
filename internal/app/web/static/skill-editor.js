import {draftSession} from './draft.js';
import {readSkillZip} from './skill-zip.js';
import {area,button,el,field,link,notice,text} from './controls.js';
import {skillFiles} from './skill-files.js';

export function skillEditor({item,path,section,storage,api,renderMarkdown,importMarkdown,embedded=false,onSave,onPublish,onDiscard,onTry,refresh}) {
  const d=item?.definition||{};
  const name=text(d.name,true);
  name.placeholder='例如：会议纪要整理';
  const description=area(d.description,3);
  description.placeholder='例如：需要从会议记录中提取决定和待办时';
  const key=text(d.key||'skill-'+crypto.randomUUID().slice(0,8),true);
  key.readOnly=!!item;
  const heading=el('h1',{},item?.name||'新建 Skill');
  const information=el('section',{class:'skill-editor-info agent-detail-card'},
    field('名称',name),field('适用场景（可选）',description),field('唯一标识',key));

  let session;
  const workspace=skillFiles({instructions:d.instructions,attachments:item?.attachments,path,
    editable:true,storage,readText:async file=>(await api('/skills/'+(session?.item()?.id??item.id)+'/draft/file?format=text&path='+encodeURIComponent(file))).text,renderMarkdown});
  const picker=el('input',{type:'file',accept:'.md,.zip,text/markdown,application/zip',hidden:true,'aria-label':'选择 SKILL.md'});
  const importError=notice(), preview=el('div',{class:'import-review',hidden:true});
  const files=el('section',{class:'skill-editor-files'},picker,importError,preview,workspace.node);
  const tabs=el('div',{class:'skill-editor-tabs',role:'group','aria-label':'Skill 编辑分区'});
  const fileTab=button('文件',()=>show('files'));
  const infoTab=button('基本信息',()=>show('info'));
  function show(tab) {
    information.hidden=tab!=='info';files.hidden=tab!=='files';
    infoTab.setAttribute('aria-pressed',String(tab==='info'));
    fileTab.setAttribute('aria-pressed',String(tab==='files'));
  }
  tabs.append(fileTab,infoTab);
  show(section==='info'?'info':'files');
  for(const input of [name,key])input.addEventListener('invalid',()=>show('info'));

  const chooseMarkdown=button('导入 SKILL.md / ZIP',()=>{show('files');picker.click();},'skill-import-button');
  picker.onchange=async()=>{
    const file=picker.files[0];if(!file)return;
    preview.hidden=true;importError.textContent='';
    try{
      const zipped=/\.zip$/i.test(file.name);
      if(!zipped&&file.size>1024*1024)throw Error('文件超过 1 MiB');
      const archive=zipped?await readSkillZip(file):null;
      if(archive?.entries.length&&!storage)throw Error('导入附件前请先配置私有存储');
      const draft=await importMarkdown(archive?archive.markdown:await file.text());
      const apply=button('应用到草稿',()=>{
        if(draft.name)name.value=draft.name;
        if(draft.description)description.value=draft.description;
        if(!session.item()&&key.value===key.defaultValue&&/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$/.test(draft.name))key.value=draft.name;
        if(name.value)heading.textContent=name.value;
        workspace.setInstructions(draft.instructions);
        if(archive)workspace.replaceFiles(archive.entries);
        session.changed();preview.hidden=true;
      });
      preview.replaceChildren(archive?el('p',{},'应用后将替换全部附件，共 '+archive.entries.length+' 个。'+archive.entries.map(e=>e.path).join('、')):'',el('p',{},(draft.name||file.name)+' · '+draft.instructions.length+' 字符'),
        el('small',{},draft.extra_metadata?'会带入名称、适用场景和正文。其他元数据将跳过。':'会带入文件里的名称、适用场景和正文。'),
        el('div',{class:'actions'},apply,button('取消导入',()=>{preview.hidden=true;})));
      preview.hidden=false;
    }catch(error){importError.textContent=error.message;}finally{picker.value='';}
  };
  name.addEventListener('input',()=>{heading.textContent=name.value.trim()||item?.name||'新建 Skill';});

  const form=el('form',{class:'workspace skill-editor',novalidate:true});
  session=draftSession({api,kind:'skills',item,form,embedded,refresh,
    read:async()=>({name:name.value,description:description.value,key:key.value,...await workspace.read()}),
    validate:()=>{
      if(!name.value.trim()){show('info');name.focus();throw Error('请填写 Skill 名称');}
      if(workspace.pending?.())throw Error('请先完成文件操作');
    },
    afterSave(next,sent,creating){
      key.readOnly=true;
      workspace.committed(sent);
      onSave?.(next,sent,creating);
    },
    afterPublish:result=>onPublish(result,workspace.currentPath()),afterDiscard:onDiscard});
  const actions=el('div',{class:'toolbar agent-heading-row'},heading,session.common);
  const tryButton=onTry?button('试用 Skill',async()=>{
    try{await onTry(await session.flush());}catch(err){session.error.textContent=err.message;}
  }):null;
  form.append(el('header',{class:'agent-detail-heading'},embedded?null:link('‹ Skill 管理','skills'),actions),
    el('div',{class:'skill-editor-nav'},tabs,el('div',{class:'actions'},tryButton,chooseMarkdown)),session.error,information,files);
  return {form,session};
}
