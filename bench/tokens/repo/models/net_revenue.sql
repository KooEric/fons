-- Net revenue: delivered and returned orders, minus every refund paid on them.
create table analytics.net_revenue_monthly as
select substr(o.created_at, 1, 7) as month,
       sum(o.total_amount) - coalesce(sum(r.refunded), 0) as net_revenue
from orders o
left join (select order_id, sum(amount) as refunded from refunds group by order_id) r on r.order_id = o.id
where o.status in ('delivered', 'returned')
group by 1;
