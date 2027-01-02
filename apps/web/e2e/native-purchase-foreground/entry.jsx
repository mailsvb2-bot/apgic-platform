// Browser-based rendering of the actual native React components; only React Native host primitives and synthetic HTTP are adapted.
import React,{useState,useCallback} from 'react';
import {createRoot} from 'react-dom/client';
import NativeConsultationPurchaseHistory from '../../../mobile/src/native-consultation-purchase-history.tsx';
const owner='00000000-0000-4000-8000-000000000001',order='00000000-0000-4000-8000-000000000002',booking='00000000-0000-4000-8000-000000000003',date='2026-12-27T00:00:00Z';
const row={order_id:order,booking_id:booking,order_created_at:date,starts_at:date,ends_at:date,specialist_name:'test',specialist_profession:'PSYCHOLOGIST',state:'COMPLETED',consultation_state:'COMPLETED',consultation_purchase:{amount_minor:100,currency:'RUB',attempt_state:'SUCCEEDED',payment_verified:true,refund_state:'NOT_REQUESTED',requires_reconciliation:false}};
const ready={booking_id:booking,role:'CLIENT',booking_state:'COMPLETED',consultation_state:'COMPLETED',opens_at:date,closes_at:'2026-12-27T01:00:00Z'};
const result={booking_id:booking,state:'COMPLETED',provider_instance_id:'synthetic-provider',completion_evidence_ref:'fixture-evidence'};
const W=window; W.posts=[]; W.moved=false; W.hold=false; W.revoked=false;W.release=null;
window.fetch=async (input,init)=>{
 const url=new URL(String(input)),method=init?.method??'GET';
 if(url.pathname.endsWith('/consultation-purchases')){
  const exact=url.searchParams.has('booking_id');if(exact&&W.hold){await new Promise(resolve=>{W.release=resolve;});W.hold=false;}
  const items=exact?(W.revoked?[]:[row]):(W.moved?[]:[row]);
  return Response.json({identity_id:owner,observed_at:date,items});
 }
 if(url.pathname.endsWith('/ready'))return Response.json(ready);
 if(url.pathname.endsWith('/result'))return Response.json(result);
 if(url.pathname.endsWith('/outcome')){
  if(method==='POST'){const body=JSON.parse(String(init?.body));W.posts.push(body);if(W.posts.length===1)return new Response(null,{status:503});return Response.json({booking_id:booking,progress:body.progress,match_satisfaction:body.match_satisfaction,reported_at:date,idempotent:true});}
  return new Response(null,{status:404});
 }
 return new Response(null,{status:404});
};
function App(){const [selected,setSelected]=useState(null);const lost=useCallback(()=>{throw Error('session lost')},[]);return <NativeConsultationPurchaseHistory baseURL='https://apgic.invalid' identity={owner} sessionCookie='signed=fixture' zone='UTC' consultationEnabled selected={selected} onSelect={setSelected} onSessionLost={lost}/>;}
createRoot(document.getElementById('root')!).render(<App/>);
