import {button,catalogTable,el,link,notice} from './controls.js';

const dateFormatter=new Intl.DateTimeFormat('zh-CN',{
  year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit'
});

export function revisionList(base,head,versions,actionLabel,{executionRevision,selectExecution,resourceName}={}) {
  const error=notice();
  const selectors=[];
  const rows=versions.map(version=>{
    const id=version.revision;
    const current=id===executionRevision;
    const actions=el('div',{class:'revision-actions'},link(actionLabel,base+'/v/'+id,'trial-action'));
    if(selectExecution&&!current){
      const select=button('设为执行版本',async()=>{
        for(const action of selectors)action.disabled=true;
        error.textContent='';
        try{await selectExecution(id);}
        catch(err){error.textContent=err.message;}
        finally{for(const action of selectors)action.disabled=false;}
      },'revision-set');
      select.setAttribute('aria-label','将 v'+id+' 设为执行版本');
      selectors.push(select);
      actions.append(select);
    }
    return el('tr',{class:current?'revision-current':undefined},
      el('th',{scope:'row'},
        el('div',{class:'revision-identity'},el('strong',{},'v'+id),
          current?el('span',{class:'revision-current-label'},'当前执行版本'):null,
          id===head&&!current?el('span',{class:'muted'},'最新修订'):null),
        version.name&&version.name!==resourceName?el('small',{class:'revision-name'},version.name):null),
      el('td',{},version.author||'—'),
      el('td',{},el('time',{datetime:version.created_at},dateFormatter.format(new Date(version.created_at)))),
      el('td',{},actions));
  });
  const columns=['版本','创建人','创建时间','操作'];
  const body=el('tbody',{},...(rows.length?rows:[el('tr',{},el('td',{class:'empty',colspan:columns.length},'暂无版本'))]));
  return el('div',{class:'revision-list'},error,catalogTable('版本记录',columns,body));
}
