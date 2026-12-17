# Import by the network, the interface if there is one and the next hop
# if there is one.
terraform import ios_static_route.default '0.0.0.0/0 192.0.2.1'
terraform import ios_static_route.lab '198.51.100.0/24 Serial0/0/0:1'
