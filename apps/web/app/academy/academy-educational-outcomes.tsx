"use client";
import {useCallback,useEffect,useRef,useState} from "react";
import {educationalOutcomeLabel,readEducationalOutcomes,watchEducationalOutcomes,type EducationalOutcomePage,type OutcomeKind,type OutcomeRequest} from "../../../../packages/contracts/src/academy-educational-outcomes.ts";

const request:OutcomeRequest=async(path,owner,signal)=>{
 const response=await fetch(path,{credentials:"same-origin",cache:"no-store",headers:owner?{"X-Academy-Identity":owner}:undefined,signal});
 if(!response.ok)throw Error("История решений не подтверждена.");return response.json();
};
export default function AcademyEducationalOutcomes({kind}:{kind:OutcomeKind}){
 const title=kind==="GRADE"?"История моих оценок":"История решений по апелляциям";
 const [open,setOpen]=useState(false),[page,setPage]=useState<EducationalOutcomePage|null>(null),[after,setAfter]=useState(""),[selected,setSelected]=useState(""),[previous,setPrevious]=useState<string[]>([]),[notice,setNotice]=useState("");
 const epoch=useRef(0),owner=useRef<string|undefined>(undefined);
 const close=useCallback(()=>{epoch.current++;owner.current=undefined;setOpen(false);setPage(null);setAfter("");setSelected("");setPrevious([]);},[]);
 useEffect(()=>{
  const hide=()=>{if(document.visibilityState!=="visible"){close();setNotice("")}};
  const switched=()=>{close();setNotice("")};
  document.addEventListener("visibilitychange",hide);window.addEventListener("apgic:client-session-established",switched);
  return()=>{document.removeEventListener("visibilitychange",hide);window.removeEventListener("apgic:client-session-established",switched);epoch.current++};
 },[close]);
 useEffect(()=>{
  if(!open)return;const generation=epoch.current;
  return watchEducationalOutcomes(signal=>readEducationalOutcomes(request,kind,owner.current,selected?"":after,selected,signal),
   ()=>epoch.current===generation&&document.visibilityState==="visible",
   value=>{owner.current=value.identity_id;setPage(value);setNotice("")},
   ()=>{close();setNotice("История не подтверждена. Проверьте текущую учётную запись и полномочия.")});
 },[open,kind,after,selected,close]);
 function navigate(nextAfter:string,stack:string[]){epoch.current++;setPage(null);setSelected("");setAfter(nextAfter);setPrevious(stack);}
 function select(id:string){epoch.current++;setPage(null);setSelected(id);}
 return <section className="panel" aria-label={title}>
  <h3>{title}</h3>
  {!open?<button onClick={()=>{epoch.current++;setNotice("");setOpen(true)}}>Открыть {title.toLowerCase()}</button>:<button onClick={()=>{close();setNotice("")}}>Закрыть {title.toLowerCase()}</button>}
  {notice&&<p role="status">{notice}</p>}
  {open&&(!page?<p role="status">Проверяем полномочия и историю.</p>:<>
   {selected&&<button onClick={()=>{epoch.current++;setPage(null);setSelected("")}}>Назад к истории</button>}
   {page.items.length===0&&<p>Завершённых решений пока нет.</p>}
   {page.items.map(item=><article key={item.id}>
    <h4>{item.course_title} — {item.lesson_title}</h4>
    <p>Попытка {item.attempt_no} · {educationalOutcomeLabel(item.decision)} · Исходная оценка: {item.original_score}/100 · {new Date(item.decided_at).toLocaleString("ru-RU")}</p>
    {selected?<p>Подтверждённое решение. ID: {item.id}. Основание: {item.evidence_ref||"не указано"}. Исходная оценка сохранена.</p>:<button onClick={()=>select(item.id)}>Проверить решение</button>}
   </article>)}
   {!selected&&previous.length>0&&<button onClick={()=>navigate(previous.at(-1)??"",previous.slice(0,-1))}>Более новые решения</button>}
   {!selected&&page.next_cursor&&<button onClick={()=>navigate(page.next_cursor??"",[...previous,after])}>Более ранние решения</button>}
  </>)}
 </section>;
}
