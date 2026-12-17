import { api } from './client'

interface DataResponse<T> {
  data: T
}

/** The server's Web Push public key (base64url): the `applicationServerKey` a device subscribes with. */
export async function getPushConfig(): Promise<{ public_key: string }> {
  const res = await api.get<DataResponse<{ public_key: string }>>('/user/push')
  return res.data.data
}

/** Stores this device's push subscription for the signed-in user; storing the same endpoint again moves it to that user. */
export async function storePushSubscription(sub: PushSubscriptionJSON): Promise<void> {
  await api.post('/user/push/subscriptions', sub)
}

export async function deletePushSubscription(endpoint: string): Promise<void> {
  await api.delete('/user/push/subscriptions', { params: { endpoint } })
}

/** Sends one notification to this device only. Resolves when the push service accepted it; rejects with the API's error otherwise. */
export async function sendPushTest(endpoint: string): Promise<void> {
  await api.post('/user/push/test', { endpoint })
}
