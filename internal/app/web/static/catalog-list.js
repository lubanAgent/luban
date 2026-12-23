import {deleteCell} from './delete-dialog.js';
import {button, catalogTable, el, link, text} from './controls.js';

const dateTime=new Intl.DateTimeFormat('zh-CN',{
  year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit'
});
const emptyCell=()=>el('span',{class:'muted'},'—');

function nameCell(item,base) {
  return el('td',{class:'catalog-name'},
    link(item.name||item.key||'未命名',item.head_no?base:base+'/edit','catalog-title'),
    item.draft_id?link((item.head_no?'继续编辑':'尚未保存版本')+' · 草稿',base+'/edit','draft-link'):null,
    item.description?el('small',{class:'catalog-description',title:item.description},item.description):null);
}

function status(label,active=false) {
  return el('span',{class:'catalog-status'+(active?' active':'')},label);
}

function relationList(items,render) {
  items=items||[];
  return items.length?el('ul',{class:'catalog-relations'},...items.map(item=>el('li',{},render(item)))):emptyCell();
}

function bindingCell(items,kind) {
  return el('td',{class:'catalog-dependencies'},relationList(items,binding=>{
    const version=binding.revision?'/v/'+binding.revision:'';
    const label=(binding.name||'#'+binding.id)+(binding.revision?' · v'+binding.revision:'');
    return binding.name?link(label,kind+'/'+binding.id+version):el('small',{},label+'（不可见）');
  }));
}

function agentRow(item,remove) {
  const base='agents/'+item.id;
  return el('tr',{},nameCell(item,base),el('td',{},item.created_by||emptyCell()),
    bindingCell(item.skills,'skills'),bindingCell(item.tools,'tools'),
    el('td',{},item.execution_revision?link('v'+item.execution_revision,base+'/v/'+item.execution_revision):el('span',{class:'muted'},'未指定')),
    el('td',{},status(item.enabled?'启用':'已停用',item.enabled)),
    el('td',{},el('time',{datetime:item.created_at},dateTime.format(new Date(item.created_at)))),deleteCell(item.name,()=>remove(item)));
}

function skillRow(item,remove) {
  const base='skills/'+item.id;
  const refs=item.references||[];
  const activeRefs=refs.filter(ref=>!ref.agent_deleted);
  const current=activeRefs.some(ref=>ref.latest);
  const refStatus=current?'已引用':activeRefs.length?'仅历史引用':refs.length?'仅已删除智能体引用':'暂无可见引用';
  const blocked=activeRefs.length?'「'+item.name+'」仍被未删除智能体的当前或历史版本引用，无法删除。':'';
  return el('tr',{},nameCell(item,base),
    el('td',{},item.head_no?link('v'+item.head_no,base+'/v/'+item.head_no):emptyCell()),
    el('td',{},status(refStatus,current)),
    el('td',{class:'catalog-dependencies'},relationList(refs,ref=>link(
      ref.name+' · v'+ref.revision+(ref.agent_deleted?'（已删除）':ref.latest?'':'（历史）'),'agents/'+ref.id+'/v/'+ref.revision))),
    el('td',{},status(item.enabled?'启用':'已停用',item.enabled)),
    deleteCell(item.name,()=>remove(item),blocked));
}

const layouts={
  agents:{
    label:'Agent',
    title:'智能体管理',
    headings:['智能体名称 / 描述','创建人','引用的 Skill','引用的 Tool','使用版本','启用状态','创建时间','操作'],
    row:agentRow
  },
  skills:{
    label:'Skill',
    headings:['Skill 名称 / 描述','当前版本','引用状态','引用的 Agent','启用状态','操作'],
    row:skillRow
  }
};

export function catalogListing(kind,items,go,api,navigation) {
  const {label,title,headings,row}=layouts[kind];
  const placeholder='搜索名称、描述或标识';
  const search=el('input',{type:'search',placeholder,'aria-label':placeholder});
  const body=el('tbody');
  async function remove(item){
    await api('/'+kind+'/'+item.id,'DELETE');
    items=items.filter(row=>row.id!==item.id);
    paint();
  }
  function paint() {
    const query=search.value.trim().toLowerCase();
    const matches=items.filter(item=>[item.name,item.description,item.key].join(' ').toLowerCase().includes(query));
    body.replaceChildren(...matches.map(item=>row(item,remove)));
    if(!matches.length){
      body.append(el('tr',{},el('td',{colspan:headings.length,class:'empty'},query?'无匹配资源':'暂无可见的 '+label)));
    }
  }
  search.oninput=paint;
  paint();
  return el('section',{class:'workspace catalog-workspace catalog-'+kind},
    el('div',{class:'toolbar'},el('h1',{},navigation?.title||title||label+' 管理'),button('新建 '+label,()=>go(kind+'/new'),'primary')),
    navigation?.tabs,el('div',{class:'search'},search),catalogTable(label+' 列表',headings,body));
}
