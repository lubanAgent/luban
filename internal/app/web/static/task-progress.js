import {el} from './controls.js';

const actionNames={model:'模型',function:'函数',tool:'工具',skill:'Skill'};
const builtInActions=new Map([
  ['read_skill_file','读取 Skill 附件'],['skill','加载 Skill']
]);
const actionLabel=entry=>entry.display_name||(entry.kind==='tool'||entry.kind==='skill'?builtInActions.get(entry.name):'')||entry.name;
const stepStatuses={pending:'未开始',running:'执行中',success:'成功',error:'失败',skipped:'已跳过',stopped:'已停止',interrupted:'已中断',unused:'未执行'};

export function taskProgressPanel(){
  const headline=el('p',{class:'task-progress-summary',role:'status'});
  const list=el('ol',{class:'task-progress-steps',tabindex:0,'aria-label':'执行步骤与动作'});
  const node=el('section',{class:'agent-detail-card task-progress',hidden:true},
    el('h2',{},'执行进度'),headline,list);
  const rows=new Map();
  let last='';
  function update(progress,status){
    const key=[progress?.attempt,progress?.version,status].join(':');
    if(key===last)return;
    last=key;
    node.hidden=!progress;
    if(!progress)return;
    const workflow=progress.mode==='workflow';
    const entries=workflow?progress.steps||[]:progress.actions||[];
    const index=entries.findIndex(entry=>entry.status==='running');
    const completed=entries.filter(entry=>['success','skipped','stopped'].includes(entry.status)).length;
    const terminal=['success','error','interrupted','stopped'].includes(status);
    if(workflow){
      headline.textContent=index>=0&&!terminal?
        '第 '+(index+1)+' / '+entries.length+' 步 · '+entries[index].name:
        '已完成 '+completed+' / '+entries.length+' 步';
    }else{
      const lastAction=entries.at(-1);
      headline.textContent=lastAction?'第 '+Math.max(1,progress.round||0)+' 轮 · '+(actionNames[lastAction.kind]||'动作')+' · '+actionLabel(lastAction):
        '等待开始模型调用';
    }
    if(progress.attempt>1)headline.textContent='第 '+progress.attempt+' 次执行 · '+headline.textContent;
    const visible=new Set();
    for(const [i,entry] of entries.entries()){
      const id=workflow?'step-'+i:progress.attempt+'-'+entry.id;
      visible.add(id);
      let row=rows.get(id);
      if(!row){
        const title=el('strong');
        const detail=el('small',{class:'muted'});
        const state=el('span',{class:'task-step-state'});
        const item=el('li',{},el('div',{},title,detail),state);
        row={item,title,detail,state};
        rows.set(id,row);
        list.append(item);
      }
      const state=terminal&&entry.status==='running'?'interrupted':terminal&&entry.status==='pending'?'unused':entry.status;
      const label=actionLabel(entry);
      row.title.textContent=workflow?(i+1)+'. '+label:label;
      row.title.title=label!==entry.name?entry.name:'';
      row.detail.textContent=(workflow||!entry.round?'':'第 '+entry.round+' 轮 · ')+(actionNames[entry.kind]||'');
      row.state.textContent=stepStatuses[state]||state;
      row.state.dataset.state=state;
    }
    for(const [id,row] of rows){
      if(!visible.has(id)){row.item.remove();rows.delete(id);}
    }
  }
  return {node,update};
}
