# Import by the file, and the alias if it has one.
terraform import ios_tftp_server_file.firmware flash:term11.default.loads
terraform import ios_tftp_server_file.tones 'flash:/phones/g3-tones.xml alias United_States/g3-tones.xml'
