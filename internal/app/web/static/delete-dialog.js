import {button,el,notice} from './controls.js';

export function deleteButton(name,remove,{blocked=''}={}){
  const trigger=button('删除',()=>{
    const parent=trigger.closest('main');
    const error=notice();
    let busy=false;
    const title=el('h2',{},blocked?'无法删除':'确认删除');
    const dismiss=button(blocked?'关闭':'取消',()=>dialog.close());
    dismiss.autofocus=true;
    const confirm=blocked?null:button('确认删除',async()=>{
      if(busy)return;
      busy=confirm.disabled=dismiss.disabled=true;
      error.textContent='';
      try{
        await remove();
        dialog.close();
      }catch(err){
        error.textContent=err.message;
      }finally{
        busy=confirm.disabled=dismiss.disabled=false;
      }
    },'delete-confirm');
    const dialog=el('dialog',{class:'delete-dialog','aria-label':title.textContent},title,
      el('p',{},blocked||'确定删除「'+name+'」吗？'),error,
      el('div',{class:'actions delete-dialog-actions'},dismiss,confirm));
    dialog.addEventListener('cancel',event=>{if(busy)event.preventDefault();});
    dialog.addEventListener('close',()=>{
      dialog.remove();
      if(trigger.isConnected)trigger.focus();
      else parent.querySelector('input[type="search"]')?.focus();
    },{once:true});
    parent.append(dialog);
    dialog.showModal();
  },'delete-trigger');
  return trigger;
}

export function deleteCell(name,remove,blocked=''){
  return el('td',{class:'catalog-row-actions'},deleteButton(name,remove,{blocked}));
}
