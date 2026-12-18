import {el,button,field,notice,option} from './controls.js';
import {runTable} from './run-table.js';

function runQuery(filters){
  const query=new URLSearchParams();
  for(const key of ['agent_id','revision','page']){
    if(filters.get(key))query.set(key,filters.get(key));
  }
  for(const [fieldName,param,days] of [['start','from',0],['end','before',1]]){
    const value=filters.get(fieldName);
    if(!value)continue;
    const date=new Date(value+'T00:00:00');
    if(Number.isNaN(date.getTime()))throw Error('请选择有效的日期');
    date.setDate(date.getDate()+days);
    query.set(param,date.toISOString());
  }
  return query;
}

export function runHistoryPage(agents,filters,api,go){
  const currentAgent=filters.get('agent_id')||'';
  const currentRevision=filters.get('revision')||'';
  const agent=el('select',{},option('','全部智能体',!currentAgent),
    ...agents.map(item=>option(item.id,item.name,String(item.id)===currentAgent)));
  const revision=el('select',{disabled:true},option('','全部版本',true));
  const from=el('input',{type:'date',value:filters.get('start')||''});
  const to=el('input',{type:'date',value:filters.get('end')||''});
  const search=el('button',{type:'submit',class:'primary'},'查询');
  const filterError=notice();
  const history=el('div',{'aria-live':'polite'},el('p',{class:'muted'},'正在加载执行记录…'));
  const form=el('form',{class:'run-history-filters'},
    field('智能体',agent),field('版本',revision),field('开始日期',from),field('结束日期',to),
    el('div',{class:'run-filter-actions'},search,button('重置',()=>go('runs'))));

  let revisionRequest=0;
  async function loadRevisions(selected=''){
    const request=++revisionRequest;
    const id=agent.value;
    revision.replaceChildren(option('','全部版本',true));
    revision.disabled=true;
    filterError.textContent='';
    if(!id){
      search.disabled=false;
      return;
    }
    search.disabled=true;
    try{
      const versions=await api('/agents/'+encodeURIComponent(id)+'/revisions');
      if(request!==revisionRequest)return;
      revision.append(...versions.map(v=>option(v.revision,'v'+v.revision,String(v.revision)===selected)));
      revision.disabled=false;
    }catch(err){
      if(request===revisionRequest)filterError.textContent=err.message;
    }finally{
      if(request===revisionRequest)search.disabled=false;
    }
  }
  agent.onchange=()=>loadRevisions();
  form.onsubmit=e=>{
    e.preventDefault();
    filterError.textContent='';
    if(from.value&&to.value&&from.value>to.value){
      filterError.textContent='结束日期不能早于开始日期';
      return;
    }
    const values=new URLSearchParams();
    for(const [key,value] of [['agent_id',agent.value],['revision',revision.value],['start',from.value],['end',to.value]]){
      if(value)values.set(key,value);
    }
    go(values.size?'runs?'+values:'runs');
  };

  function changePage(page){
    const params=new URLSearchParams(filters);
    if(page>1)params.set('page',page);
    else params.delete('page');
    go(params.size?'runs?'+params:'runs');
  }

  async function loadRuns(){
    try{
      const result=await api('/runs?'+runQuery(filters));
      const page=Number(filters.get('page')||1);
      const returnTo='#/runs'+(filters.size?'?'+filters:'');
      history.replaceChildren(runTable(result.items,returnTo));
      if(page>1||result.items.length){
        const previous=button('上一页',()=>changePage(page-1));
        previous.disabled=page===1;
        const next=button('下一页',()=>changePage(page+1));
        next.disabled=!result.has_more;
        history.append(el('nav',{class:'run-history-pagination','aria-label':'分页'},previous,
          el('span',{},'第 '+page+' 页 · 每页 '+result.page_size+' 条'),next));
      }
    }catch(err){
      history.replaceChildren(el('p',{class:'notice',role:'alert'},err.message));
    }
  }
  loadRevisions(currentRevision);
  loadRuns();

  return el('section',{class:'catalog-workspace run-history-page'},el('h1',{},'任务记录'),form,filterError,history);
}
