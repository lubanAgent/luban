import {functionFields,functionSource} from './capabilities.js';
import {button,el,field,link,notice,option} from './controls.js';

export function functionRegistration(catalog) {
  const dialog=el('dialog',{class:'form-dialog','aria-label':'登记函数'});
  function open(initial,onSave,lockKey=false) {
    const fields=functionFields(initial,lockKey);
    const error=notice();
    const cancel=button('取消',()=>dialog.close());
    const save=button('登记并引用',async()=>{
      save.disabled=cancel.disabled=true;
      error.textContent='';
      try{
        const item=await catalog.create(fields.read());
        dialog.close();
        onSave(item);
      }catch(err){error.textContent=err.message;}
      finally{save.disabled=cancel.disabled=false;}
    },'primary');
    dialog.replaceChildren(el('h2',{},'登记函数'),fields.node,error,
      el('div',{class:'actions form-dialog-actions'},cancel,save));
    dialog.onkeydown=event=>{
      if(event.key==='Enter'&&event.target.tagName==='INPUT'){
        event.preventDefault();
        save.click();
      }
    };
    dialog.showModal();
  }
  dialog.addEventListener('close',()=>dialog.replaceChildren());
  return {node:dialog,open};
}

export function functionBinding(step,catalog,registration) {
  const select=el('select',{});
  const hint=el('small',{class:'binding-hint'});
  const legacy=step.func&&!step.function_id&&!step.importedFunction;
  const register=button('登记函数',()=>registration.open({
    function_key:step.func||'',name:step.name||''
  },item=>{paint(item.id);select.onchange();}),'text-action');
  function paint(id) {
    const items=catalog.items.filter(item=>item.enabled||item.id===id);
    select.replaceChildren(option('','选择已登记函数',!id),...items.map(item=>
      option(item.id,item.name+' · '+functionSource(item)+(item.enabled?'':'（已停用）'),item.id===id)));
    if(id&&!items.some(item=>item.id===id)){
      select.append(option(id,(step.func||'#'+id)+'（不可见）',true));
    }
    const selected=items.find(item=>item.id===id);
    hint.textContent=selected?.signature||(legacy&&!id?'已保存的函数标识为 '+step.func:
      step.func&&!id?'导入函数 '+step.func+' 待确认引用':'');
  }
  select.onchange=()=>paint(Number(select.value));
  paint(step.function_id||0);
  return {
    node:el('div',{class:'function-binding'},field('引用函数',select),hint,register),
    read(){
      const id=Number(select.value);
      return {function_id:id||undefined,func:catalog.items.find(item=>item.id===id)?.function_key||
        (id||legacy?step.func:'')};
    }
  };
}

export function reviewImportedFunctions(result,catalog,registration) {
  const node=el('div',{class:'function-import-review'});
  const keys=[...new Set(result.flow.filter(step=>step.type==='function').map(step=>step.func))];
  const selections=new Map();
  const matches=key=>catalog.items.find(item=>item.function_key===key);
  function paint() {
    node.replaceChildren();
    if(!keys.length)return;
    node.append(el('h3',{},'确认函数引用'));
    const available=keys.filter(key=>!selections.has(key)&&matches(key)?.enabled);
    if(available.length>1)node.append(button('确认使用全部已匹配函数',()=>{
      for(const key of available)selections.set(key,matches(key).id);
      paint();
    }));
    for(const key of keys){
      const existing=matches(key);
      const selected=selections.has(key);
      let action;
      if(selected)action=el('small',{},'已确认引用');
      else if(existing?.enabled)action=button('确认使用',()=>{selections.set(key,existing.id);paint();});
      else if(existing)action=link('查看已停用函数','functions/'+existing.id);
      else action=button('登记函数',()=>registration.open({function_key:key,name:result.flow.find(step=>step.func===key)?.name},
        item=>{selections.set(key,item.id);paint();},true));
      node.append(el('div',{class:'function-review-row'},el('div',{},el('strong',{},key),
        el('small',{},existing?'函数已登记 · '+existing.name+'（部署状态以试跑为准）':'尚未登记')),action));
    }
  }
  paint();
  return {node,apply:()=>result.flow.map(step=>step.type==='function'?
    {...step,importedFunction:true,function_id:selections.get(step.func)}:step)};
}
