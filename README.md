# electorate-lookup

## ideation
### backend
- address -> coordinates -> point in polygon -> check boundary local -> check boundary state -> check boundary federal

### frontend
inputs:
- address
- suburb
- postcode
- state

outputs:
- local electorate and current MP
- state electorate and current MP
- federal electorate and current MP

## details
- gnaf:
    - national database that maps street addresses into latitude and longtiude coordinates
    - use gnaf to convert a street address into lat/long
    - use lat/long to see where it falls on an electoral map