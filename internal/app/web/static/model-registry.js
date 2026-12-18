import {deleteButton} from './delete-dialog.js';
import {button, el, field, notice, option, text} from './controls.js';

const types = new Map([['openai','OpenAI 兼容'],['anthropic','Claude 兼容']]);

export function modelRegistry(models, canManage, api) {
  const registry = new Map(models.map(model => [model.id,model]));
  const list = el('div',{class:'model-registry-list'});
  const add = button('添加模型',()=>openEditor(),'primary');
  const view = el('section',{class:'editor'},
    el('header',{class:'toolbar'},el('h1',{},'智能体可用模型管理'),canManage?add:null));
  const error = notice();
  const status = el('p',{class:'muted model-registry-status',role:'status'});
  const name = text('',true);
  name.placeholder = '例如：deepseek-v4-pro-0813';
  const type = el('select',{},...[...types].map(([key,label])=>option(key,label)));
  const title = el('h2',{id:'model-editor-title'});
  const submit = el('button',{type:'submit',class:'primary'},'添加模型');
  const cancel = button('取消',()=>dialog.close());
  const form = el('form',{},title,field('模型名',name),
    field('类型',el('span',{class:'model-select'},type)),error,
    el('div',{class:'actions form-dialog-actions'},cancel,submit));
  const dialog = el('dialog',{class:'form-dialog model-editor-dialog','aria-labelledby':'model-editor-title'},form);
  let editing = null;
  let trigger = add;
  let busy = false;
  function openEditor(model, opener=add) {
    if(busy)return;
    editing = model?.id ?? null;
    trigger = opener;
    name.value = model?.name ?? '';
    type.value = model?.type ?? 'openai';
    title.textContent = model ? '编辑模型' : '添加模型';
    submit.textContent = model ? '保存修改' : '添加模型';
    error.textContent = status.textContent = '';
    dialog.showModal();
    name.focus();
  }
  function row(model) {
    const actions = el('div',{class:'model-registry-actions'});
    const editButton = button('编辑',()=>openEditor(model,editButton));
    const remove=deleteButton(model.name,async()=>{
      if(busy)throw Error('正在保存模型，请稍后再试');
      busy=true;
      error.textContent=status.textContent='';
      try{
        await api('/models/'+model.id,'DELETE');
        registry.delete(model.id);
        paint();
      }finally{busy=false;}
    });
    actions.append(editButton,remove);
    return el('div',{class:'model-registry-row'},el('strong',{},model.name),
      el('span',{class:'badge'},types.get(model.type)||model.type),canManage?actions:null);
  }
  function paint() {
    const entries = [...registry.values()].sort((a,b)=>a.name.localeCompare(b.name));
    list.replaceChildren(...(entries.length ? entries.map(row) : [el('p',{class:'empty'},'暂无已登记的模型')]));
  }
  if(canManage){
    dialog.addEventListener('cancel',event=>{if(busy)event.preventDefault();});
    dialog.addEventListener('close',()=>{(trigger.isConnected?trigger:add).focus();});
    form.onsubmit = async event=>{
      event.preventDefault();
      if(busy)return;
      busy = submit.disabled = cancel.disabled = true;
      error.textContent = status.textContent = '';
      try {
        const saved = await api(editing===null ? '/models' : '/models/'+editing,editing===null ? 'POST' : 'PUT',
          {name:name.value,type:type.value});
        registry.set(saved.id,saved);
        paint();
        dialog.close();
        status.textContent = (editing===null ? '已添加 ' : '已更新 ')+saved.name;
      }catch(err){error.textContent=err.message;}finally{busy=submit.disabled=cancel.disabled=false;}
    };
    view.append(dialog,status);
  }
  paint();
  view.append(el('h2',{},'已登记模型'),list);
  return view;
}
