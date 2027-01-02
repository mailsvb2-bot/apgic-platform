import {test} from 'node:test';
import assert from 'node:assert/strict';
import {requireBankStatus,reconcileBankOrderReadback} from '../../../packages/contracts/src/academy-bank-purchase.ts';
const order='123e4567-e89b-42d3-a456-426614174015',course='123e4567-e89b-42d3-a456-426614174016',entitlement='123e4567-e89b-42d3-a456-426614174018';
const active=requireBankStatus({order_id:order,course_id:course,course_title:'Course',ordered_at:'2026-10-01T10:00:00Z',amount_minor:129900,currency:'RUB',payment_state:'SUCCEEDED',provider_reference_recorded:true,entitlement_active:true,entitlement_id:entitlement,requires_reconciliation:false,next_action:'OPEN_COURSE'});
const refunded=requireBankStatus({...active,entitlement_active:false,refund_state:'SUCCEEDED',refund_id:entitlement,refund_verified:true,next_action:'REFUNDED'});
test('current signed denial wins in either response order; confirmed refund remains the whole original evidence',()=>{
 for(const pair of [[active,refunded],[refunded,active]]){
  const result=reconcileBankOrderReadback(pair[0],pair[1]);
  assert.deepEqual(result,refunded);assert.equal(result.entitlement_active,false);
 }
 const pending=requireBankStatus({...active,entitlement_active:false,next_action:'WAIT_REFUND',refund_state:'PENDING',refund_id:entitlement});
 assert.deepEqual(reconcileBankOrderReadback(active,pending),pending);
 assert.deepEqual(reconcileBankOrderReadback(pending,active),pending);
});
test('unrelated or contradictory immutable purchase and entitlement cannot produce a course link',()=>{
 assert.throws(()=>reconcileBankOrderReadback(active,{...active,amount_minor:1}));
 assert.throws(()=>reconcileBankOrderReadback(active,{...active,course_id:order}));
 assert.throws(()=>reconcileBankOrderReadback(active,{...active,entitlement_id:course}));
 assert.throws(()=>reconcileBankOrderReadback(refunded,{...refunded,refund_id:course}));
 assert.deepEqual(reconcileBankOrderReadback(active,active),active);
});

import {readBankOrderDetail} from './academy-purchase-readback.ts';
test('actual signed reader rechecks newest projection, permits list-only outage, rejects owner conflict',async()=>{
 const identity='123e4567-e89b-42d3-a456-426614174021';
 const nativeFetch=globalThis.fetch;let exact=active,projection=refunded,listStatus=200,owner=identity,requests:string[]=[];
 globalThis.fetch=async (input,init)=>{
  const path=String(input);requests.push(path);assert.equal(new Headers(init?.headers).get('X-Checkout-Identity'),identity);
  return path.endsWith('/'+order)?Response.json(exact):Response.json({identity_id:owner,orders:[projection]},{status:listStatus});
 };
 try{
  assert.deepEqual(await readBankOrderDetail(order,identity,undefined,course,true),refunded);
  assert.deepEqual(requests,['/v1/academy/bank/orders/'+order,'/v1/academy/bank/orders']);
  exact=refunded;projection=active;assert.deepEqual(await readBankOrderDetail(order,identity,undefined,course,true),refunded);
  listStatus=503;assert.deepEqual(await readBankOrderDetail(order,identity,undefined,course,true),refunded);
  await assert.rejects(readBankOrderDetail(order,identity,undefined,course,false));
  listStatus=403;await assert.rejects(readBankOrderDetail(order,identity,undefined,course,true));
  listStatus=200;owner=order;await assert.rejects(readBankOrderDetail(order,identity,undefined,course,true));
  owner=identity;projection={...active,amount_minor:1};await assert.rejects(readBankOrderDetail(order,identity,undefined,course,true));
 }finally{globalThis.fetch=nativeFetch;}
});
