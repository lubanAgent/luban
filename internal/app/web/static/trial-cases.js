import {el,button,field,area,text,notice} from './controls.js';
import {deleteButton} from './delete-dialog.js';

// One renderer for new tasks, saved examples, and the example editor.
export function taskFields(definition,initial){
  const list=el('div',{class:'trial-input-fields'});
  if(!definition.input_schema||definition.input_schema.type==='string'){
    const input=area(typeof initial==='string'?initial:'',4);
    input.required=true;
    list.append(field('任务输入',input));
    return {list,read:()=>input.value,compatible:initial===undefined||typeof initial==='string'};
  }
  const props=definition.input_schema?.properties||{};
  const values=Object.entries(props).map(([key,spec])=>{
    const input=area(typeof initial?.[key]==='string'?initial[key]:'',2);
    list.append(field(spec.title||key,input));
    return [key,input];
  });
  const compatible=initial===undefined||(
    initial!==null && typeof initial==='object' && Object.keys(initial).length===values.length &&
    values.every(([key])=>typeof initial[key]==='string'&&!props[key].format));
  return {list,read:()=>Object.fromEntries(values.map(([key,input])=>[key,input.value])),compatible};
}

export function casePanel(path,api,editable,onChange){
  const endpoint=path+'/cases';
  const picker=el('div',{class:'case-picker',role:'group','aria-label':'选择预设用例'});
  const info=el('div',{'aria-live':'polite',class:'case-preview'});
  const controls=el('div',{class:'case-controls'});
  const add=button('＋ 新增用例',()=>edit(null),'trial-action');
  const root=el('fieldset',{class:'trial-cases',hidden:true},el('legend',{},'预设用例'),
    el('div',{class:'case-bar'},el('strong',{},'选择用例'),controls,editable?add:null),picker,info);
  const drafts=new Map();
  let revision,current,inputs,request=0,selected='',choices;
  function reset(message){
    inputs=current=null;
    controls.replaceChildren();
    info.replaceChildren(el('small',{},message));
    onChange();
  }
  function show(){
    if(!revision||!current)return;
    const saved=current;
    const draftKey=revision.revision+'/'+saved.id+'/'+saved.version;
    const data=taskFields(revision.definition,drafts.get(draftKey)??saved.input);
    if(editable){
      controls.replaceChildren(button('编辑用例',()=>edit(saved),'trial-action'),
        deleteButton(saved.name,async()=>{
          await api(endpoint+'/'+saved.id,'DELETE',{version:saved.version});
          await load('');
        }));
    }
    if(!data.compatible){
      inputs=null;
      info.replaceChildren(el('p',{class:'notice'},'此用例按 v'+saved.revision+' 保存，输入字段与当前版本不匹配。请切换版本，或编辑用例后再试跑。'));
      onChange();
      return;
    }
    inputs=data;
    const hint=el('small',{},'修改仅用于本次试跑，不会覆盖预设。');
    const restore=button('恢复预设',()=>{drafts.delete(draftKey);show();},'trial-action');
    restore.hidden=true;
    data.list.oninput=()=>{
      drafts.set(draftKey,data.read());
      hint.textContent=saved.context?'已修改输入。背景仅对应原预设。':'已修改输入，不会覆盖预设。';
      restore.hidden=false;
    };
    if(drafts.has(draftKey))data.list.oninput();
    const entry=el('div',{class:'case-entry'},data.list,el('div',{class:'case-notes'},hint,restore));
    const context=saved.context?el('section',{class:'case-context'},el('h3',{},'用例背景'),
      el('div',{},saved.context),el('small',{},'仅供参考，不随任务提交')):null;
    info.replaceChildren(el('div',{class:'case-body'},context,entry));
    onChange();
  }
  function failed(error){
    reset(error.message);
    info.append(button('重新加载',()=>load(selected),'trial-action'));
  }
  async function choose(id){
    const ticket=++request;
    selected=id;
    for(const b of picker.children)b.setAttribute('aria-pressed',String(b.value===id));
    reset('正在读取用例…');
    try{
      const saved=await api(endpoint+'/'+id);
      if(ticket!==request)return;
      current=saved;
      show();
    }catch(err){if(ticket===request)failed(err);}
  }
  async function load(preferred){
    const ticket=++request;
    picker.replaceChildren();
    reset('正在读取预设用例…');
    try{
      const list=await api(endpoint);
      if(ticket!==request)return;
      choices=list;
      for(const item of list){
        const opt=button(item.name+(item.owner_id===0?' · 共享':''),()=>choose(item.id));
        opt.value=item.id;
        picker.append(opt);
      }
      if(!list.length){reset('暂无预设用例。'+(editable?'点击「新增用例」保存第一组输入。':''));return;}
      await choose(list.find(item=>item.id===preferred)?.id||list[0].id);
    }catch(err){if(ticket===request)failed(err);}
  }
  function edit(saved){
    const target=revision;
    const title=saved?'编辑用例':'新增用例';
    const name=text(saved?.name,true);
    name.maxLength=100;
    name.autofocus=true;
    const context=area(saved?.context,4);
    context.placeholder='可填写背景、对话记录或任务说明，仅在调试页展示';
    const data=taskFields(target.definition,saved?.input);
    const error=notice();
    const cancel=button('取消',()=>dialog.close());
    const save=el('button',{class:'primary'},'保存用例');
    const editor=el('form',{},el('h2',{},title),
      el('small',{},'按 v'+target.revision+' 的输入字段保存，可供同一智能体的兼容版本复用。'),
      field('用例名称',name),field('用例背景（选填）',context),
      !data.compatible?el('p',{class:'notice'},'输入结构已变化。保存将用当前版本的字段替换原预设，请确认后再保存。'):null,
      data.list,error,el('div',{class:'actions function-dialog-actions'},cancel,save));
    const dialog=el('dialog',{class:'function-dialog case-editor','aria-label':title},editor);
    dialog.onclose=()=>dialog.remove();
    dialog.oncancel=event=>{if(save.disabled)event.preventDefault();};
    editor.onsubmit=async event=>{
      event.preventDefault();
      if(save.disabled)return;
      save.disabled=cancel.disabled=true;
      error.textContent='';
      try{
        const row=await api(saved?endpoint+'/'+saved.id:endpoint,saved?'PUT':'POST',{
          name:name.value,context:context.value,expected:saved?.expected,source_run_id:saved?.source_run_id,revision:target.revision,version:saved?.version,input:data.read()});
        dialog.close();
        await load(row.id);
      }catch(err){error.textContent=err.message;}
      finally{save.disabled=cancel.disabled=false;}
    };
    root.closest('main').append(dialog);
    dialog.showModal();
  }
  return {root,read:()=>inputs?.read(),ready:()=>!!inputs,
    display(active,visible,busy){
      root.hidden=!visible;
      root.disabled=busy||!visible||!active;
      if(!visible||!active)return;
      const changed=active!==revision;
      revision=active;
      if(!choices&&!request)load('');
      else if(changed)show();
    }};
}
