"use client";

import {useEffect,useState} from "react";

type Profile={id:string;display_name:string;profession_code:string;review_state:string; evidence:{id:string;kind:string;topic_id:string;reference:string;state:string}[]};

export default function AdminPage(){
 const [profiles,setProfiles]=useState<Profile[]>([]);
 const [status,setStatus]=useState("Загрузка…");
 useEffect(()=>{
  const controller=new AbortController();
  fetch("/v1/admin/specialists/pending",{credentials:"include",cache:"no-store",signal:controller.signal})
   .then(async response=>{
    if(!response.ok)throw new Error(response.status===401?"Войдите в систему.":response.status===403?"Нет полномочий модератора.":"Очередь недоступна.");
    const data=await response.json() as {profiles:Profile[]};
    setProfiles(data.profiles);setStatus("");
   }).catch(error=>{if(!controller.signal.aborted)setStatus(error.message);});
  return ()=>controller.abort();
 },[]);
 return <main className="panel"><h1>Администрирование APGIC</h1><h2>Очередь модерации специалистов</h2>
 {status?<p role="status">{status}</p>:profiles.length===0?<p>Нет заявок на проверку.</p>:profiles.map(p=><article key={p.id}><h3>{p.display_name}</h3><p>{p.profession_code} · {p.review_state}</p><ul>{p.evidence.map(e=><li key={e.id}>{e.kind} · {e.topic_id} · {e.state} · {e.reference}</li>)}</ul></article>)}
 </main>;
}
