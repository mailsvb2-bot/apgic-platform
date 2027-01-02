// The actual native purchase list, exact read and navigation owner; host and HTTP are synthetic.
import React,{useCallback} from 'react';
import {createRoot} from 'react-dom/client';
import NativeAcademyPersonalPurchases from '../../../mobile/src/native-academy-personal-purchases.tsx';
const W=window;
const identity='00000000-0000-4000-8000-000000000001',order='00000000-0000-4000-8000-000000000002',course='00000000-0000-4000-8000-000000000003';
const paid={order_id:order,course_id:course,course_title:'Fixture Course',ordered_at:'2026-12-27T00:00:00Z',amount_minor:10000,currency:'RUB',payment_state:'SUCCEEDED',provider_reference_recorded:true,entitlement_active:true,entitlement_id:'00000000-0000-4000-8000-000000000004',requires_reconciliation:false,next_action:'OPEN_COURSE'};
W.reads=[];W.openedURLs=[];W.lost=0;W.onTestOpenURL=async url=>W.openedURLs.push(url);
W.fetch=async (input,init)=>{
 const path=new URL(String(input)).pathname;
 if(init?.method!=='GET'||new Headers(init.headers).get('X-Checkout-Identity')!==identity)throw Error('wrong owner or mutation');
 W.reads.push(path);
 if(path==='/v1/academy/bank/orders'){
  if(W.historyDenied)return new Response(null,{status:403});
  if(W.historyDown)return new Response(null,{status:503});
  return Response.json({identity_id:identity,orders:[paid]});
 }
 if(path==='/v1/academy/bank/orders/'+order){
  if(W.holdExact)await new Promise(resolve=>{W.releaseExact=resolve});
  return Response.json(paid);
 }
 return new Response(null,{status:404});
};
function App(){const onLost=useCallback(()=>W.lost++,[]);return <NativeAcademyPersonalPurchases baseURL='https://apgic.invalid' identity={identity} sessionCookie='signed=fixture' onSessionLost={onLost}/>;}
createRoot(document.getElementById('root')!).render(<App/>);
