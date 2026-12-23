import {dialog,decide,diff} from './draft.js';
import {button,catalogTable,el,link,notice} from './controls.js';

const dateFormatter=new Intl.DateTimeFormat('zh-CN',{
  year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit'
});

export function revisionList(base,head,versions,actionLabel,{executionRevision,selectExecution,resourceName,api,editable}={}) {
  const error=notice();
  const selectors=[];
  const rows=versions.map(version=>{
    const id=version.revision;
    const current=id===executionRevision;
    const actions=el('div',{class:'revision-actions'},link(actionLabel,base+'/v/'+id,'trial-action'));
    if(editable)actions.append(link('基于此版编辑',base+'/edit?base='+id,'trial-action'));
    if(api&&head>1)actions.append(button('对比',async()=>{
      try{
        const target=el('select',{'aria-label':'对照版本'},...versions.filter(v=>v.revision!==id).map(v=>el('option',{value:v.revision},'v'+v.revision)));
        const view=el('div');
        dialog('v'+id+' 版本对比',el('div',{class:'actions'},'对照版本',target),view);
        target.onchange=async()=>{
          const other=target.value;
          view.textContent='读取中…';
          try{
            const [a,b]=await Promise.all([other,id].map(v=>api('/'+base+'/revisions/'+v)));
            if(other===target.value)view.replaceChildren(diff({...a.definition,files:a.attachments},{...b.definition,files:b.attachments},['v'+other,'v'+id]));
          }catch(err){view.textContent=err.message;}
        };
        target.onchange();
      }catch(err){error.textContent=err.message;}
    },'trial-action'));
    if(selectExecution&&!current){
      const select=button('设为执行版本',async()=>{
        for(const action of selectors)action.disabled=true;
        error.textContent='';
        try{
          const message=(executionRevision?'v'+executionRevision:'未指定')+' → v'+id+'。只有后续提交的任务会使用此版本，已提交的任务不受影响。';
          if(await decide('设为执行版本',message,'确认切换'))await selectExecution(id);
        }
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
        version.change_note?el('small',{class:'revision-name'},version.change_note):null,
        version.name&&version.name!==resourceName?el('small',{class:'revision-name'},version.name):null),
      el('td',{},version.author||'—'),
      el('td',{},el('time',{datetime:version.created_at},dateFormatter.format(new Date(version.created_at)))),
      el('td',{},actions));
  });
  const columns=['版本','创建人','创建时间','操作'];
  const body=el('tbody',{},...(rows.length?rows:[el('tr',{},el('td',{class:'empty',colspan:columns.length},'暂无版本'))]));
  return el('div',{class:'revision-list'},error,catalogTable('版本记录',columns,body));
}
