import {area, el, field, link, notice, text} from './controls.js';
import {parameters} from './parameters.js';

const validKey=/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$/;

export function toolEditor(item, save) {
  const definition=item?.definition??{};
  const back=item?'tools/'+item.id:'tools';
  const toolName=el('input',{value:definition.impl_ref??'',required:true,maxlength:item?255:96,
    autocomplete:'off',spellcheck:'false',placeholder:'例如：count_text'});
  const displayName=text(definition.name,true);
  displayName.placeholder='例如：文本计数';
  displayName.maxLength=160;
  const usage=area(definition.description,3);
  usage.placeholder='例如：统计文本的 Unicode 码点数，包含空白';
  const input=parameters('输入参数',definition.input_schema??{type:'object'});

  const error=notice();
  const submit=el('button',{type:'submit',class:'primary'},item?'保存修改':'登记 Tool');
  const form=el('form',{class:'editor tool-editor'},
    link('‹ 返回',back),
    el('h1',{},item?'编辑 Tool':'新建 Tool'),
    el('div',{class:'basic-fields tool-names'},
      field('显示名称',displayName),field('工具名',toolName)),
    field('什么时候用（可选）',usage),input.node,
    el('footer',{class:'editor-footer'},error,el('div',{class:'actions'},link('取消',back),submit)));
  form.onsubmit=async event=>{
    event.preventDefault();
    submit.disabled=true;
    error.textContent='';
    try {
      const implRef=item?toolName.value:toolName.value.trim();
      const name=displayName.value.trim();
      if(!name){displayName.focus();throw Error('请填写显示名称');}
      if(!implRef.trim()){toolName.focus();throw Error('请填写工具名');}
      if(!item&&!validKey.test(implRef)){
        toolName.focus();
        throw Error('工具名使用 1 至 96 位字母、数字、点、横线或下划线，以字母或数字开头。');
      }
      await save({
        key:item?.key??implRef,name,description:usage.value,
        kind:definition.kind??'go',impl_ref:implRef,access_mode:definition.access_mode??'read',
        input_schema:input.read()
      });
    } catch(err) {
      error.textContent=err.message==='标识已存在，请更换标识'?'这个工具名已登记，请使用其他名称。':err.message;
    } finally {
      submit.disabled=false;
    }
  };
  return form;
}
