import {area,button,el,field,link,notice,text} from './controls.js';
import {skillFiles,skillFilePath} from './skill-files.js';

export function skillEditor({item,path,section,storage,readText,renderMarkdown,importMarkdown,save}) {
  const d=item?.definition||{};
  const base=item?'skills/'+item.id:'skills';
  const name=text(d.name,true);
  name.placeholder='例如：会议纪要整理';
  const description=area(d.description,3);
  description.placeholder='例如：需要从会议记录中提取决定和待办时';
  const key=text(d.key||'skill-'+crypto.randomUUID().slice(0,8),true);
  key.readOnly=!!item;
  const heading=el('h1',{},item?.name||'新建 Skill');
  const information=el('section',{class:'skill-editor-info agent-detail-card'},
    field('名称',name),field('适用场景（可选）',description),field('唯一标识',key));

  const workspace=skillFiles({instructions:d.instructions,attachments:item?.attachments,path,
    editable:true,storage,readText,renderMarkdown});
  const picker=el('input',{type:'file',accept:'.md,text/markdown',hidden:true,'aria-label':'选择 SKILL.md'});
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

  const chooseMarkdown=button('导入 SKILL.md',()=>{show('files');picker.click();},'skill-import-button');
  picker.onchange=async()=>{
    const file=picker.files[0];if(!file)return;
    preview.hidden=true;importError.textContent='';
    try{
      if(file.size>1024*1024)throw Error('文件超过 1 MiB');
      const draft=await importMarkdown(await file.text());
      const apply=button('应用到草稿',()=>{
        if(draft.name)name.value=draft.name;
        if(draft.description)description.value=draft.description;
        if(!item&&key.value===key.defaultValue&&/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$/.test(draft.name))key.value=draft.name;
        if(name.value)heading.textContent=name.value;
        workspace.setInstructions(draft.instructions);preview.hidden=true;
      });
      preview.replaceChildren(el('p',{},(draft.name||file.name)+' · '+draft.instructions.length+' 字符'),
        el('small',{},draft.extra_metadata?'会带入名称、适用场景和正文。其他元数据将跳过。':'会带入文件里的名称、适用场景和正文。'),
        el('div',{class:'actions'},apply,button('取消导入',()=>{preview.hidden=true;})));
      preview.hidden=false;
    }catch(error){importError.textContent=error.message;}finally{picker.value='';}
  };
  name.addEventListener('input',()=>{heading.textContent=name.value.trim()||item?.name||'新建 Skill';});

  const error=notice();
  const submit=el('button',{class:'primary'},item?'保存新修订':'创建 Skill');
  const cancel=link('取消',skillFilePath(base,path),'agent-button');
  const form=el('form',{class:'workspace skill-editor'},
    el('header',{class:'agent-detail-heading'},link('‹ Skill 管理','skills'),
      el('div',{class:'toolbar agent-heading-row'},heading,el('div',{class:'actions agent-heading-actions'},cancel,submit)),
      item?el('p',{class:'skill-edit-version muted'},'编辑 v'+item.revision):null),
    el('div',{class:'skill-editor-nav'},tabs,chooseMarkdown),error,information,files);
  form.onsubmit=async event=>{
    event.preventDefault();submit.disabled=true;error.textContent='';
    try{
      if(!name.value.trim()){show('info');name.focus();throw Error('请填写 Skill 名称');}
      const values=await workspace.read().catch(err=>{show('files');throw err;});
      await save({base:item?.revision||0,name:name.value,description:description.value,key:key.value,...values},workspace.currentPath());
    }catch(err){error.textContent=err.message;}finally{submit.disabled=false;}
  };
  return form;
}
