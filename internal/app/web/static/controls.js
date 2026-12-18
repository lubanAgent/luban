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
const area = (value='', rows=6) => el('textarea',{rows},value || '');
const notice = () => el('p',{class:'notice',role:'alert'});
const option = (value,label,chosen=false) => el('option',{value,selected:chosen},label);
const revisions = (head,current=head) => Array.from({length:head},(_,i)=>option(head-i,'第 '+(head-i)+' 版',head-i===current));
function catalogTable(label, headings, body) {
  return el('div',{class:'catalog-table'},el('table',{'aria-label':label},
    el('thead',{},el('tr',{},...headings.map(heading=>el('th',{scope:'col'},heading)))),body));
}
function bindings(d, skills, tools, defaults=false) {
  const rows=el('div',{class:'binding-picker'});
  const selectedSkills=new Map((d.skills||[]).map(b=>[b.id,b.revision]));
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
  const read=()=>({skills:[...selectedSkills].map(([id,revision])=>({id,revision})),tools:[...selectedTools]});
  const changed=()=>rows.dispatchEvent(new Event('selectionchange'));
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
          rev.hidden=!check.checked;
          rev.onchange=()=>{selectedSkills.set(item.id,Number(rev.value));changed();};
          row.append(rev);
        }
        check.onchange=()=>{
          if(check.checked && isSkill)selectedSkills.set(item.id,Number(rev.value));
          else if(check.checked)selectedTools.add(item.id);
          else selected.delete(item.id);
          if(isSkill)syncFileChoice();
          else if(item.id===file?.id)fileChoiceEdited=true;
          if(rev)rev.hidden=!check.checked;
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
