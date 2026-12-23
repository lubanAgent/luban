function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(attrs)) {
    if (key.startsWith('on')) node.addEventListener(key.slice(2), value);
    else if (key === 'class') node.className = value || '';
    else if (value !== undefined && value !== false) node.setAttribute(key, value === true ? '' : value);
  }
  node.append(...children.filter(x => x !== undefined && x !== null));
  return node;
}
const link = (label, path, css) => el('a', {href:'#/'+path, class:css}, label);
const button = (label, fn, css) => el('button', {type:'button', onclick:fn, class:css}, label);
const field = (name, input) => el('label',{class:'field'},name,input);
const text = (value='', required=false) => el('input',{value:value || '',required});
function area(value='',rows=6){
  const input=el('textarea',{rows});
  input.value=value||'';
  return input;
}
const notice = () => el('p',{class:'notice',role:'alert'});
const option = (value,label,chosen=false) => el('option',{value,selected:chosen},label);
const revisions = (head,current=head) => Array.from({length:head},(_,i)=>option(head-i,'第 '+(head-i)+' 版',head-i===current));
function catalogTable(label, headings, body) {
  return el('div',{class:'catalog-table'},el('table',{'aria-label':label},
    el('thead',{},el('tr',{},...headings.map(heading=>el('th',{scope:'col'},heading)))),body));
}
function bindings(d, skills, tools, defaults=false) {
  const rows=el('div',{class:'binding-picker'});
  const selectedSkills=new Map((d.skills||[]).map(b=>[b.id,b.draft_id||b.revision]));
  const selectedTools=new Set(d.tools||[]);
  const ready=key=>tools.find(t=>t.key===key&&t.enabled&&!t.unavailableReason);
  const file=ready('read_skill_file');

  let fileChoiceEdited=false;
  let redrawTools=()=>{};
  function syncFileChoice(){
    if(!defaults||!file||fileChoiceEdited)return;
    if(selectedSkills.size)selectedTools.add(file.id);else selectedTools.delete(file.id);
    redrawTools();
  }
  const read=()=>({skills:[...selectedSkills].map(([id,value])=>typeof value==='number'?{id,revision:value}:{id,revision:0,draft_id:value}),tools:[...selectedTools]});
  const changed=()=>rows.dispatchEvent(new CustomEvent('selectionchange',{bubbles:true}));
  const skillValue=value=>/^\d+$/.test(value)?Number(value):value;
  function group(items,selected,isSkill) {
    const name=isSkill?'Skill':'Tool';
    const list=el('div',{class:'binding-list'});
    const section=el('section',{},el('h3',{},name),list);
    const visible=items.filter(x=>x.enabled||selected.has(x.id));
    for(const id of selected.keys()){
      if(!visible.some(x=>x.id===id))visible.push({id,name:'#'+id,key:'',unavailable:true});
    }
    const search=text();search.type='search';search.placeholder='查找 '+name;search.setAttribute('aria-label',search.placeholder);
    function show() {
      const query=search.value.trim().toLowerCase();
      list.replaceChildren();
      for(const item of visible.filter(x=>(x.name+' '+x.key).toLowerCase().includes(query))){
        const check=el('input',{type:'checkbox',checked:selected.has(item.id)});
        const status=item.unavailable?'（无权限）':!item.enabled?'（已停用）':item.unavailableReason?'（'+item.unavailableReason+'）':'';
        const row=el('div',{class:'choice'},el('label',{},check,item.name+status));
        let rev;
        if(isSkill && !item.unavailable){
          rev=el('select',{'aria-label':item.name+' 修订'},...revisions(item.head_no,selectedSkills.get(item.id)||item.head_no));
          const selected=selectedSkills.get(item.id);
          if(item.draft_id)rev.append(option(item.draft_id,'当前草稿',selected===item.draft_id||(!item.head_no&&!selected)));
          if(typeof selected==='string'&&selected!==item.draft_id)rev.append(option(selected,'原草稿已失效',true));
          const edit=button('编辑并联调',()=>rows.dispatchEvent(new CustomEvent('editskill',{
            bubbles:true,detail:{id:item.id,revision:skillValue(rev.value)}})),'trial-action');
          edit.hidden=rev.hidden=!check.checked;
          rev.onchange=()=>{selectedSkills.set(item.id,skillValue(rev.value));changed();};
          row.append(rev,edit);
        }
        check.onchange=()=>{
          if(check.checked && isSkill)selectedSkills.set(item.id,skillValue(rev.value));
          else if(check.checked)selectedTools.add(item.id);
          else selected.delete(item.id);
          if(isSkill)syncFileChoice();
          else if(item.id===file?.id)fileChoiceEdited=true;
          if(rev)row.lastElementChild.hidden=rev.hidden=!check.checked;
          if((!item.enabled||item.unavailableReason)&&!check.checked)check.disabled=true;
          changed();
        };
        if((!item.enabled||item.unavailableReason)&&!check.checked)check.disabled=true;
        list.append(row);
      }
      if(!list.childElementCount)list.append(el('small',{},query?'没有匹配项':'暂无可选的 '+name));
    }
    if(visible.length>5){section.insertBefore(search,list);search.oninput=show;}
    if(!isSkill)redrawTools=show;
    show();rows.append(section);
  }
  group(skills,selectedSkills,true);group(tools,selectedTools,false);
  return {rows,read};
}

export {el, link, button, field, text, area, notice, option, revisions, bindings, catalogTable};
