resource "ios_ssh_pubkey" "operator" {
  username   = "operator"
  public_key = "ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQCf11tH7HYu+M3UdlQ/yvATfbn4+gwdWADwv17HK32AgIysgbTsDO0hvlwz0uDLVLyRyY9NQ1s+z6whX7Uw+yIge+f/6VE90bLdsajijKaJIfb/6pVej4iIIQ++EAcCj1UT7CBL+si3jjmghY3NDJlTCFqjPcsexyWQjFCziEHlEgtF7jfTe3ZoHDO/tyYVWwmkxtQZfkfzfcTzNDuXouPXhbVbTL4BaRmkzclXrLu+K5Dbc8r1QtEt+nbWnkttOO18gdrV+L5gN0WJE3PGMPD+ZKxM1Eidb6IBX2SZMu068dot2G3Lqu+rw/nUHdhbu0mbNzkmh4f7bIIqilS+RFWd a@example"
}

# From the file ssh-keygen wrote.
resource "ios_ssh_pubkey" "laptop" {
  username   = "operator"
  public_key = file("~/.ssh/id_rsa.pub")
}
